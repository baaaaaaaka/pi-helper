package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/baaaaaaaka/pi-helper/node/pih-control"
)

const (
	packageName = "@earendil-works/pi-coding-agent"
	maxOutput   = 64 << 10
)

type NPM interface {
	Latest(context.Context, Runtime) (string, error)
	Install(ctx context.Context, runtime Runtime, prefix, version string) error
}

type ExecNPM struct {
	// Env overlays the process environment with the configured proxy settings.
	Env []string
}

func (n ExecNPM) Latest(ctx context.Context, r Runtime) (string, error) {
	out, err := runCommand(ctx, n.Env, r.Node, r.NPM, "view", packageName, "version", "--json")
	if err != nil {
		return "", err
	}
	var version string
	if err := json.Unmarshal([]byte(out), &version); err != nil {
		return "", fmt.Errorf("decode npm version: %w", err)
	}
	return version, nil
}

func (n ExecNPM) Install(ctx context.Context, r Runtime, prefix, version string) error {
	_, err := runCommand(ctx, n.Env, r.Node, r.NPM, "install", "--prefix", prefix, "--ignore-scripts",
		"--no-audit", "--no-fund", packageName+"@"+version)
	return err
}

type commandOutput struct {
	buf bytes.Buffer
}

func (w *commandOutput) Write(p []byte) (int, error) {
	if len(p) > maxOutput-w.buf.Len() {
		return 0, errors.New("command output exceeds limit")
	}
	return w.buf.Write(p)
}

func runCommand(ctx context.Context, env []string, executable string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	guardCommand(cmd)
	if len(env) != 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	nodecache.SetUser(cmd, "")
	var stdout, stderr commandOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s", executable, err, strings.TrimSpace(stderr.buf.String()))
	}
	return stdout.buf.String(), nil
}
