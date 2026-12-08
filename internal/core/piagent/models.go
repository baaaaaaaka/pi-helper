package piagent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/limitbuffer"
	"github.com/baaaaaaaka/pi-helper/node/pih-control"
)

const (
	maxModelOutput         = 4 << 20
	maxModelQueries        = 4096
	modelQueryLimit        = 30 * time.Second
	modelExitLimit         = 2 * time.Second
	modelInventoryLifetime = time.Minute
)

// PiModels uses the selected Pi installation's own registry and settings.
type PiModels struct {
	Node, Entry, Cwd, AgentDir string
	CacheDir                   string
	Now                        func() time.Time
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
	stderr  *limitbuffer.Buffer
	queries int
}

func (a *Adapter) Models(ctx context.Context) ([]engine.Model, error) {
	pi := a.cfg.Pi
	if pi.Node == "" || pi.Entry == "" || pi.Cwd == "" || pi.AgentDir == "" {
		return nil, errors.New("Pi model discovery is not configured")
	}
	if err := a.models.lifetime.Err(); err != nil {
		return nil, err
	}
	return a.inventory.models(ctx, pi, func(ctx context.Context) ([]engine.Model, error) {
		return a.models.list(ctx, pi)
	})
}

type modelInventory struct {
	mu     sync.Mutex
	loaded time.Time
	files  modelFiles
	values []engine.Model
}

type modelInput struct {
	info os.FileInfo
	hash [sha256.Size]byte
}

type modelFiles [4]modelInput

func (pi PiModels) snapshot(previous modelFiles) (modelFiles, bool) {
	paths := [...]string{
		filepath.Join(pi.AgentDir, "models.json"),
		filepath.Join(pi.AgentDir, "auth.json"),
		filepath.Join(pi.AgentDir, "settings.json"),
		filepath.Join(pi.Cwd, ".pi", "settings.json"),
	}
	var files modelFiles
	for i, path := range paths {
		input, err := snapshotModelInput(path, previous[i])
		if err != nil {
			return files, false
		}
		files[i] = input
	}
	return files, true
}

func snapshotModelInput(path string, previous modelInput) (modelInput, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		// Pi initializes absent auth.json to an empty object during discovery.
		return modelInput{hash: sha256.Sum256([]byte("{}"))}, nil
	}
	if err != nil {
		return modelInput{}, err
	}
	if old := previous.info; old != nil && info.Size() == old.Size() && info.ModTime().Equal(old.ModTime()) && os.SameFile(info, old) {
		return previous, nil
	}
	const maxModelInput = 4 << 20
	if !info.Mode().IsRegular() || info.Size() > maxModelInput {
		return modelInput{}, fmt.Errorf("cannot fingerprint Pi model input %s", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return modelInput{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxModelInput+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return modelInput{}, err
	}
	if len(data) > maxModelInput {
		return modelInput{}, errors.New("Pi model input exceeded the fingerprint size limit")
	}
	return modelInput{info: info, hash: modelInputHash(filepath.Base(path), data)}, nil
}

func modelInputHash(name string, data []byte) [sha256.Size]byte {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &fields); err != nil {
		return sha256.Sum256(data)
	}
	if name == "settings.json" {
		// The host records that it has shown Pi's changelog. That write
		// does not affect the provider registry or model settings.
		delete(fields, "lastChangelogVersion")
	}
	if canonical, err := json.Marshal(fields); err == nil {
		return sha256.Sum256(canonical)
	}
	return sha256.Sum256(data)
}

func (files modelFiles) matches(previous modelFiles) bool {
	for i, input := range files {
		if input.hash != previous[i].hash {
			return false
		}
	}
	return true
}

func (i *modelInventory) models(ctx context.Context, pi PiModels, discover func(context.Context) ([]engine.Model, error)) ([]engine.Model, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := pi.Now()
	files, cacheable := pi.snapshot(i.files)
	// Credentials and settings changes take effect on the next command.
	// The deadline bounds reuse when an extension or provider changes its own data.
	if cacheable && !i.loaded.IsZero() && !now.Before(i.loaded) && now.Sub(i.loaded) < modelInventoryLifetime && files.matches(i.files) {
		i.files = files
		return cloneModels(i.values), nil
	}
	models, err := discover(ctx)
	i.loaded = time.Time{}
	if err == nil && cacheable {
		i.values, i.files, i.loaded = cloneModels(models), files, now
	}
	return models, err
}

func cloneModels(models []engine.Model) []engine.Model {
	out := slices.Clone(models)
	for i := range out {
		out[i].Efforts = slices.Clone(out[i].Efforts)
	}
	return out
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
	cmd := exec.Command(pi.Node, nodecache.PiGCFlag, "--input-type=module", "--eval", modelsScript, pi.Entry, pi.Cwd, pi.AgentDir, strconv.Itoa(maxModelQueries))
	p := &modelProcess{cmd: cmd, stderr: limitbuffer.New(maxModelOutput, "Pi model discovery exceeded output limit")}
	cmd.Dir, cmd.Stderr, cmd.WaitDelay = pi.Cwd, p.stderr, modelExitLimit
	if pi.CacheDir != "" {
		nodecache.Set(cmd, pi.CacheDir, pi.Entry)
	}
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
