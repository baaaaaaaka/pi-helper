package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const (
	localDelay           = 10 * time.Second
	localRestartDelay    = time.Second
	localHealthyRun      = 10 * time.Minute
	localDelayCap        = 5 * time.Minute
	localRestartLimit    = 999
	localRestartExit     = 75
	localShutdownTimeout = 10 * time.Second
	maxLocalLogBytes     = 4 << 20
)

func (m *Manager) supervisorLockPath() string {
	return filepath.Join(m.cfg.StateDir, "local-supervisor.lock")
}

func (m *Manager) localRunning() (bool, error) {
	lock := flock.New(m.supervisorLockPath())
	locked, err := lock.TryRLock()
	if err != nil {
		return false, err
	}
	if locked {
		return false, lock.Unlock()
	}
	return true, nil
}

func (m *Manager) localStatus() (bool, error) {
	exists, err := regularFile(m.supervisorLockPath())
	if err != nil || !exists {
		return false, err
	}
	return m.localRunning()
}

func (m *Manager) runLocal(ctx context.Context, action Action) ([]byte, error) {
	cfg, err := m.readLocal(ctx)
	if err != nil {
		return nil, err
	}
	switch action {
	case Enable, Disable:
		return m.setLocalEnabled(ctx, cfg, action)
	case Status:
		running, err := m.localStatus()
		if err != nil {
			return nil, err
		}
		return fmt.Appendf(nil, "Local supervisor: enabled=%t running=%t\n", cfg.enabled, running), nil
	case LoginStart:
		if !cfg.enabled {
			return nil, nil
		}
		return nil, m.startLocal(ctx, cfg.spec)
	case Start:
		return nil, m.startLocal(ctx, cfg.spec)
	case Stop:
		return nil, m.stopLocal(ctx)
	case Restart:
		if err := m.stopLocal(ctx); err != nil {
			return nil, err
		}
		return nil, m.startLocal(ctx, cfg.spec)
	default:
		return nil, fmt.Errorf("unsupported Teams service action for local supervisor: %s", action)
	}
}

func (m *Manager) setLocalEnabled(ctx context.Context, cfg localConfig, action Action) ([]byte, error) {
	enabled := action == Enable
	if cfg.enabled != enabled {
		cfg.enabled = enabled
		if err := m.writeLocal(ctx, cfg); err != nil {
			return nil, err
		}
	}
	if !enabled {
		return []byte("Local supervisor disabled. Running processes are not stopped by disable; use stop for that.\n"), nil
	}
	if cfg.backend == WSLStartup {
		return []byte("Local supervisor configured.\n"), nil
	}
	return []byte("Local supervisor configured. This fallback does not provide machine/container reboot autostart.\n"), nil
}

func (m *Manager) uninstallLocal(ctx context.Context) error {
	if err := m.stopLocal(ctx); err != nil {
		return err
	}
	return removeConfig(m.localPath())
}

func runLocalLoop(ctx context.Context, run func() error, log io.Writer, now func() time.Time, wait func(context.Context, time.Duration) error) error {
	streak := 0
	for restart := 0; restart <= localRestartLimit; restart++ {
		if ctx.Err() != nil {
			return nil
		}
		started := now()
		err := run()
		if ctx.Err() != nil {
			return err
		}
		if _, logErr := fmt.Fprintf(log, "pih daemon exited: %v\n", err); logErr != nil {
			return errors.Join(err, logErr)
		}
		if now().Sub(started) >= localHealthyRun {
			streak = 0
		}
		delay := daemonRestartDelay(err, streak)
		streak++
		if restart < localRestartLimit {
			if err := wait(ctx, delay); err != nil {
				return nil
			}
		}
	}
	return errors.New("pih local supervisor restart limit reached")
}

func daemonRestartDelay(err error, streak int) time.Duration {
	var exited interface{ ExitCode() int }
	if errors.As(err, &exited) && exited.ExitCode() == localRestartExit {
		return localRestartDelay
	}
	delay := localDelay
	for remaining := streak; remaining > 0 && delay < localDelayCap; remaining-- {
		delay *= 2
	}
	return min(delay, localDelayCap)
}

func waitForRestart(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type localLog struct {
	file      *os.File
	remaining int64
}

func (l *localLog) Write(data []byte) (int, error) {
	count := min(int64(len(data)), l.remaining)
	n, err := l.file.Write(data[:count])
	l.remaining -= int64(n)
	if err != nil {
		return n, err
	}
	return len(data), nil
}

func (m *Manager) openLog() (*localLog, error) {
	path := filepath.Join(m.cfg.StateDir, "local-supervisor.log")
	if err := rotateLog(path); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return &localLog{file: file, remaining: max(0, maxLocalLogBytes-info.Size())}, nil
}

func rotateLog(path string) error {
	exists, err := regularFile(path)
	if err != nil || !exists {
		return err
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() < maxLocalLogBytes {
		return err
	}
	return os.Rename(path, path+".1")
}
