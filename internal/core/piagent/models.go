package piagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

const (
	maxModelOutput         = 4 << 20
	modelInventoryLifetime = time.Minute
)

// PiModels uses the selected Pi installation's own registry and settings.
type PiModels struct {
	Node, Entry, Cwd, AgentDir string
	Now                        func() time.Time
}

//go:embed models.mjs
var modelsScript string

func (a *Adapter) Models(ctx context.Context) ([]engine.Model, error) {
	pi := a.cfg.Pi
	if pi.Node == "" || pi.Entry == "" || pi.Cwd == "" || pi.AgentDir == "" {
		return nil, errors.New("Pi model discovery is not configured")
	}
	return a.inventory.models(ctx, pi, pi.discoverModels)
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

func (pi PiModels) discoverModels(ctx context.Context) ([]engine.Model, error) {
	cmd := exec.CommandContext(ctx, pi.Node, "--input-type=module", "--eval", modelsScript, pi.Entry, pi.Cwd, pi.AgentDir)
	var out, stderr modelBuffer
	cmd.Stdout, cmd.Stderr, cmd.Dir = &out, &stderr, pi.Cwd
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("Pi model discovery: %w: %s", err, stderr.String())
	}
	var models []engine.Model
	if err := json.Unmarshal(out.Bytes(), &models); err != nil {
		return nil, fmt.Errorf("Pi model discovery response: %w", err)
	}
	return models, nil
}

type modelBuffer struct{ bytes.Buffer }

func (b *modelBuffer) Write(p []byte) (int, error) {
	if len(p) > maxModelOutput-b.Len() {
		return 0, errors.New("Pi model discovery exceeded output limit")
	}
	return b.Buffer.Write(p)
}
