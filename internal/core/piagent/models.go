package piagent

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

const (
	maxModelOutput  = 4 << 20
	maxModelQueries = 4096
	modelQueryLimit = 30 * time.Second
	modelExitLimit  = 2 * time.Second
)

// PiModels uses the selected Pi installation's own registry and settings.
type PiModels struct {
	Node, Entry, Cwd, AgentDir string
}

//go:embed models.mjs
var modelsScript string

type modelLookup struct {
	mu       sync.Mutex
	lifetime context.Context
	cancel   context.CancelFunc
	process  *modelProcess
}

type modelProcess struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	replies *bufio.Scanner
	stderr  *modelBuffer
	queries int
}

func (a *Adapter) Models(ctx context.Context) ([]engine.Model, error) {
	pi := a.cfg.Pi
	if pi.Node == "" || pi.Entry == "" || pi.Cwd == "" || pi.AgentDir == "" {
		return nil, errors.New("Pi model discovery is not configured")
	}
	return a.models.list(ctx, pi)
}

func (l *modelLookup) list(ctx context.Context, pi PiModels) ([]engine.Model, error) {
	ctx, cancel := context.WithTimeout(ctx, modelQueryLimit)
	defer cancel()
	stop := context.AfterFunc(l.lifetime, cancel)
	defer stop()
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := errors.Join(ctx.Err(), l.lifetime.Err()); err != nil {
		return nil, err
	}
	if l.process == nil {
		p, err := startModelProcess(pi)
		if err != nil {
			return nil, err
		}
		l.process = p
	}
	p := l.process
	result, err := p.query(ctx)
	if err != nil {
		return nil, l.stop(err)
	}
	if p.queries == maxModelQueries {
		if err := l.stop(nil); err != nil {
			return nil, err
		}
	}
	return result.Models, result.err()
}

func (l *modelLookup) stop(cause error) error {
	p := l.process
	if p == nil {
		return nil
	}
	l.process = nil
	closeErr := p.in.Close()
	if cause != nil {
		cause = errors.Join(cause, p.kill())
	} else {
		timer := time.AfterFunc(modelExitLimit, p.cancel)
		defer timer.Stop()
	}
	if err := errors.Join(cause, closeErr, p.cmd.Wait()); err != nil {
		return fmt.Errorf("Pi model discovery: %w: %s", err, p.stderr.String())
	}
	return nil
}

func (l *modelLookup) close() {
	if l.cancel == nil {
		return
	}
	l.cancel()
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.stop(nil); err != nil {
		log.Print("piagent: model registry process did not stop cleanly")
	}
}

func startModelProcess(pi PiModels) (*modelProcess, error) {
	cmd := exec.Command(pi.Node, "--input-type=module", "--eval", modelsScript, pi.Entry, pi.Cwd, pi.AgentDir, strconv.Itoa(maxModelQueries))
	p := &modelProcess{cmd: cmd, stderr: new(modelBuffer)}
	cmd.Dir, cmd.Stderr, cmd.WaitDelay = pi.Cwd, p.stderr, modelExitLimit
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p.in, err = cmd.StdinPipe()
	if err != nil {
		return nil, errors.Join(err, out.Close())
	}
	if err := cmd.Start(); err != nil {
		return nil, errors.Join(err, p.in.Close(), out.Close())
	}
	p.replies = bufio.NewScanner(out)
	p.replies.Buffer(make([]byte, bufio.MaxScanTokenSize), maxModelOutput)
	return p, nil
}

type modelReply struct {
	Models []engine.Model
	Error  string
}

func (r modelReply) err() error {
	if r.Error == "" {
		return nil
	}
	return fmt.Errorf("Pi model discovery: %s", r.Error)
}

func (p *modelProcess) query(ctx context.Context) (modelReply, error) {
	kill := context.AfterFunc(ctx, p.cancel)
	defer kill()
	if _, err := io.WriteString(p.in, "\n"); err != nil {
		return modelReply{}, errors.Join(ctx.Err(), err)
	}
	if !p.replies.Scan() {
		return modelReply{}, errors.Join(ctx.Err(), p.replies.Err(), io.ErrUnexpectedEOF)
	}
	var reply modelReply
	err := json.Unmarshal(p.replies.Bytes(), &reply)
	if !kill() {
		err = errors.Join(err, ctx.Err())
	}
	p.queries++
	return reply, err
}

func (p *modelProcess) kill() error {
	err := p.cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

func (p *modelProcess) cancel() {
	if err := p.kill(); err != nil {
		log.Print("piagent: could not terminate the model registry process")
	}
}

type modelBuffer struct{ bytes.Buffer }

func (b *modelBuffer) Write(p []byte) (int, error) {
	if len(p) > maxModelOutput-b.Len() {
		return 0, errors.New("Pi model discovery exceeded output limit")
	}
	return b.Buffer.Write(p)
}
