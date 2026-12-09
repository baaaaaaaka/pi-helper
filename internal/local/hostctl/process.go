package hostctl

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const (
	startTimeout = 30 * time.Second
	stopTimeout  = 5 * time.Second
	readyMarker  = "PIH_HOST_READY"
	maxImages    = 32
)

type ProcessConfig struct {
	Node, Entry, PiEntry, AgentDir, SessionRoot, StateDir, SocketDir string
	Resolve                                                          func(context.Context, string) (LaunchTarget, error)
}

type LaunchTarget struct {
	CWD, SessionFile string
}

func (c ProcessConfig) validate() error {
	if c.Resolve == nil || c.Node == "" {
		return errors.New("host Node executable and target resolver are required")
	}
	for _, path := range []string{c.Entry, c.PiEntry, c.AgentDir, c.SessionRoot, c.StateDir, c.SocketDir} {
		if !absolute(path) {
			return errors.New("host configuration requires normalized absolute paths")
		}
	}
	return nil
}

func absolute(path string) bool { return filepath.IsAbs(path) && filepath.Clean(path) == path }

func (c ProcessConfig) start(ctx context.Context, req Reservation) (Host, error) {
	key := req.Session.Path
	spec, err := c.Resolve(ctx, key)
	if err != nil {
		return nil, err
	}
	if !absolute(spec.CWD) || !absolute(spec.SessionFile) {
		return nil, errors.New("host target requires normalized absolute paths")
	}
	dir, err := os.MkdirTemp(c.SocketDir, "h-")
	if err != nil {
		return nil, err
	}
	var nonce [32]byte
	rand.Read(nonce[:])
	endpoint := attach.Endpoint{Path: filepath.Join(dir, "s"), Token: hex.EncodeToString(nonce[:])}
	if req.Session.HeaderID != "" {
		endpoint.Target = attach.SessionTarget{Path: spec.SessionFile, ID: req.Session.HeaderID}
	}
	ready := make(chan struct{})
	cmd := c.command(spec, endpoint, &startupOutput{ready: ready})
	if err := cmd.Start(); err != nil {
		return nil, errors.Join(err, os.Remove(dir))
	}
	h := &processHost{cmd: cmd, endpoint: endpoint, path: spec.SessionFile, done: make(chan struct{})}
	go h.wait(dir)
	return h.awaitReady(ctx, ready)
}

func (c ProcessConfig) command(spec LaunchTarget, endpoint attach.Endpoint, out io.Writer) *exec.Cmd {
	cmd := exec.Command(c.Node, c.Entry, endpoint.Path, spec.CWD, c.SessionRoot, spec.SessionFile, "--restore")
	cmd.Dir = spec.CWD
	cmd.Env = append(cmd.Environ(), "PIH_HOST_READY=1", "PIH_PI_ENTRY="+c.PiEntry, "PI_CODING_AGENT_DIR="+c.AgentDir,
		"PIH_STATE_DIR="+c.StateDir, "PIH_HOST_TOKEN="+endpoint.Token)
	cmd.Stdout, cmd.Stderr = out, os.Stderr
	cmd.WaitDelay = stopTimeout
	isolateProcess(cmd)
	return cmd
}

type startupOutput struct {
	ready chan struct{}
	line  [len(readyMarker)]byte
	size  int
}

func (w *startupOutput) Write(p []byte) (int, error) {
	if w.ready != nil {
		for _, c := range p {
			if c == '\n' {
				if w.size == len(w.line) && bytes.Equal(w.line[:], []byte(readyMarker)) {
					close(w.ready)
					w.ready = nil
					break
				}
				w.size = 0
			} else if w.size <= len(w.line) {
				if w.size < len(w.line) {
					w.line[w.size] = c
				}
				w.size++
			}
		}
	}
	return len(p), nil
}

type processHost struct {
	cmd      *exec.Cmd
	endpoint attach.Endpoint
	path     string
	done     chan struct{}
	err      error
	mu       sync.Mutex
	status   idleStatus
}

func (h *processHost) wait(dir string) {
	err := h.cmd.Wait()
	remove := os.Remove(h.endpoint.Path)
	if errors.Is(remove, os.ErrNotExist) {
		remove = nil
	}
	h.err = errors.Join(err, remove, os.Remove(dir))
	close(h.done)
}

func (h *processHost) awaitReady(ctx context.Context, ready <-chan struct{}) (Host, error) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	select {
	case <-ready:
		return h, nil
	case <-h.done:
		return nil, errors.Join(ErrHostExited, h.err)
	case <-ctx.Done():
		kill := killProcess(h.cmd)
		if kill != nil {
			return nil, errors.Join(ctx.Err(), kill)
		}
		<-h.done
		return nil, ctx.Err()
	}
}

func (h *processHost) Done() <-chan struct{} { return h.done }
func (h *processHost) Err() error            { return h.err }

func (h *processHost) Attach(ctx context.Context, size attach.Size) (Terminal, error) {
	return attach.Open(ctx, h.endpoint, size)
}

func (h *processHost) Deliver(ctx context.Context, d Delivery) error {
	if len(d.Images) > maxImages {
		return errors.New("too many images for host delivery")
	}
	images := make([]controlImage, 0, len(d.Images))
	for _, image := range d.Images {
		images = append(images, controlImage{Type: "image", MIMEType: image.MIMEType, Data: image.Data})
	}
	return withControl(ctx, h.endpoint, func(c *controlClient, t target) error {
		if t.Path != h.path {
			return errors.New("host session target changed")
		}
		var reply struct{ Status string }
		err := c.call(controlRequest{Type: "deliver", Target: &t, InputID: d.InputID, Text: &d.Text,
			Images: images, Mode: d.Mode}, &reply)
		if err == nil && reply.Status != "queued" {
			return errors.New("host did not admit input: " + reply.Status)
		}
		return err
	})
}

func (h *processHost) Activity() Activity {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.status.LastUsed == 0 {
		return Activity{}
	}
	return h.status.activity()
}

func (h *processHost) refresh(ctx context.Context) error {
	var status idleStatus
	err := withControl(ctx, h.endpoint, func(c *controlClient, _ target) error {
		return c.call(controlRequest{Type: "idle_check"}, &status)
	})
	if err != nil {
		return err
	}
	if status.Idle != (status.Token != "") || status.LastUsed <= 0 {
		return errors.New("invalid idle check response")
	}
	h.mu.Lock()
	h.status = status
	h.mu.Unlock()
	return nil
}

func (h *processHost) StopIfIdle(ctx context.Context, expected Activity) error {
	h.mu.Lock()
	status := h.status
	h.mu.Unlock()
	if !status.Idle || status.activity() != expected {
		return ErrInUse
	}
	var reply struct{ Status string }
	err := withControl(ctx, h.endpoint, func(c *controlClient, _ target) error {
		return c.call(controlRequest{Type: "save_and_stop", Token: status.Token}, &reply)
	})
	switch reply.Status {
	case "in_use":
		return ErrInUse
	case "stopping":
		return h.awaitStop()
	default:
		return errors.Join(errors.New("host did not confirm checkpoint"), err)
	}
}

func (h *processHost) awaitStop() error {
	deadline := time.NewTimer(stopTimeout)
	defer deadline.Stop()
	select {
	case <-h.Done():
		return h.Err()
	case <-deadline.C:
		if err := killProcess(h.cmd); err != nil {
			return err
		}
		<-h.Done()
		return nil
	}
}
