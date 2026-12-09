package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/gofrs/flock"
)

const (
	piUpgradeQuery = "pi-upgrade"
	piDrainLimit   = 5 * time.Minute
	piDrainTick    = 250 * time.Millisecond
	piResumeLimit  = 5 * time.Second
)

type piAdmissions struct {
	mu     sync.Mutex
	active int
	gate   chan struct{}
}

func (p *piAdmissions) begin() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gate != nil {
		return false
	}
	p.active++
	return true
}

func (p *piAdmissions) end() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.active--
	if p.active == 0 && p.gate != nil {
		close(p.gate)
	}
}

func (p *piAdmissions) pause() (<-chan struct{}, func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gate != nil {
		return nil, nil, errors.New("a Pi upgrade is already draining")
	}
	p.gate = make(chan struct{})
	if p.active == 0 {
		close(p.gate)
	}
	return p.gate, func() {
		p.mu.Lock()
		p.gate = nil
		p.mu.Unlock()
	}, nil
}

func (h *hostPool) drainPi(ctx context.Context) (_ func(), err error) {
	drained, resume, err := h.admissions.pause()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			resume()
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-drained:
	}
	resumeHosts, err := h.pausePiHosts(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.waitPiHosts(ctx); err != nil {
		resumeHosts()
		return nil, err
	}
	return func() { resumeHosts(); resume() }, nil
}

func (h *hostPool) pausePiHosts(ctx context.Context) (func(), error) {
	hosts := h.hosts()
	resumes := make([]func() error, 0, len(hosts))
	resumeAll := func() {
		for _, resume := range resumes {
			if err := resume(); err != nil {
				h.log.failure("Resume Pi host input")
			}
		}
	}
	for _, host := range hosts {
		resume, err := piagent.PauseHostInput(ctx, host.endpoint)
		if err != nil {
			select {
			case <-host.Done():
				continue
			default:
				resumeAll()
				return nil, err
			}
		}
		resumes = append(resumes, resume)
	}
	return resumeAll, nil
}

func (h *hostPool) waitPiHosts(ctx context.Context) error {
	tick := time.NewTicker(piDrainTick)
	defer tick.Stop()
	for ctx.Err() == nil {
		quiet, err := h.piHostsQuiet(ctx)
		if err != nil || quiet {
			return err
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	return ctx.Err()
}

func (h *hostPool) piHostsQuiet(ctx context.Context) (bool, error) {
	for _, host := range h.hosts() {
		status, err := piagent.CheckHost(ctx, host.endpoint)
		if err != nil {
			select {
			case <-host.Done():
				continue
			default:
				return false, err
			}
		}
		if status.Running || status.PendingInput || status.Question || status.Shell {
			return false, nil
		}
	}
	return true, nil
}

func (b *broker) servePiUpgrade(parent context.Context, conn net.Conn) error {
	if b.drainPi == nil {
		return json.NewEncoder(conn).Encode(attachReply{Error: "Pi upgrade gate is unavailable"})
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, piDrainLimit)
	defer cancel()
	disconnected := make(chan struct{})
	go func() {
		defer close(disconnected)
		var unused [1]byte
		_, _ = conn.Read(unused[:])
		cancel()
	}()
	defer func() {
		if err := conn.SetReadDeadline(time.Now()); err != nil {
			b.log.failure("Pi upgrade gate connection wake")
		}
		<-disconnected
	}()
	resume, err := b.drainPi(ctx)
	if err != nil {
		return json.NewEncoder(conn).Encode(attachReply{Error: err.Error()})
	}
	defer resume()
	if err := json.NewEncoder(conn).Encode(attachReply{}); err != nil {
		return err
	}
	select {
	case <-parent.Done():
	case <-disconnected:
	}
	return nil
}

// PiUpgradeGate holds an authenticated broker connection across activation.
type PiUpgradeGate struct{ RuntimeDir string }

func (g PiUpgradeGate) Drain(ctx context.Context) (func(), error) {
	wait, cancel := context.WithTimeout(ctx, piDrainLimit)
	defer cancel()
	conn, err := requestBroker(wait, g.RuntimeDir, attachRequest{Kind: piUpgradeQuery})
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return g.withoutDaemon()
	}
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	resume := func() { stop(); _ = conn.Close() }
	var reply attachReply
	if err := readAttach(conn, &reply); err != nil {
		resume()
		return nil, err
	}
	if reply.Error != "" {
		resume()
		return nil, errors.New(reply.Error)
	}
	return func() {
		defer resume()
		if err := conn.SetDeadline(time.Now().Add(piResumeLimit)); err != nil {
			return
		}
		if _, err := conn.Write([]byte{0}); err != nil {
			return
		}
		// The broker closes the connection after reopening admissions.
		var unused [1]byte
		_, _ = conn.Read(unused[:])
	}, nil
}

func (g PiUpgradeGate) withoutDaemon() (func(), error) {
	if err := makePrivateDir(g.RuntimeDir); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(g.RuntimeDir, "daemon.lock"))
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return nil, errors.Join(err, lock.Close(), errors.New("cannot reach the running daemon's Pi upgrade gate"))
	}
	return func() { _ = lock.Close() }, nil
}
