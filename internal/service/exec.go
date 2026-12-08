package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxCommandOutput = 256 << 10
	commandTimeout   = 2 * time.Minute
	maxErrorDetail   = 2048
)

type execRunner struct{ wsl bool }

func (r execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	output := &commandOutput{}
	if r.wsl && strings.HasSuffix(name, ".exe") {
		if _, err := exec.LookPath(name); errors.Is(err, exec.ErrNotFound) {
			paths := [...]string{filepath.Join("/mnt/c/Windows/System32", name), filepath.Join("/mnt/c/Windows/System32/WindowsPowerShell/v1.0", name)}
			for _, path := range paths {
				if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
					name = path
					break
				}
			}
		}
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = output, output
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	return output.data.Bytes(), err
}

type commandOutput struct{ data bytes.Buffer }

func (b *commandOutput) Write(p []byte) (int, error) {
	n := min(len(p), maxCommandOutput-b.data.Len())
	_, err := b.data.Write(p[:n])
	return len(p), err
}

func (m *Manager) command(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out, err := m.cfg.Runner.Run(ctx, name, args...)
	if err != nil {
		detail := string(out[:min(len(out), maxErrorDetail)])
		if detail != "" {
			return out, fmt.Errorf("%s failed: %w\n%s", name, err, strings.TrimSpace(detail))
		}
		return out, fmt.Errorf("%s failed: %w", name, err)
	}
	return out, nil
}
