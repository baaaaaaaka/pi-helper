package piagent

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

const maxModelOutput = 4 << 20

// PiModels uses the selected Pi installation's own registry and settings.
type PiModels struct {
	Node, Entry, Cwd, AgentDir string
}

//go:embed models.mjs
var modelsScript string

func (a *Adapter) Models(ctx context.Context) ([]engine.Model, error) {
	pi := a.cfg.Pi
	if pi.Node == "" || pi.Entry == "" || pi.Cwd == "" || pi.AgentDir == "" {
		return nil, errors.New("Pi model discovery is not configured")
	}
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
