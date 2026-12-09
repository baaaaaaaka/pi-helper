package pi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

type Gate interface {
	// Drain waits for active tasks after pausing new input. It returns the resume action.
	Drain(context.Context) (resume func(), err error)
}

type Manager struct {
	Root     string
	Node     NodeResolver
	NPM      NPM
	Gate     Gate
	Progress io.Writer
}

type Launch struct {
	Version string
	Node    string
	Entry   string
	runtime Runtime
	lock    *flock.Flock
	manager *Manager
}

func (l *Launch) Close() error {
	if err := errors.Join(l.runtime.Close(), l.lock.Close()); err != nil {
		return err
	}
	return l.manager.collectReleased(l.Version)
}

// Upgrade is the common installer action. An empty version selects npm's latest version.
func (m *Manager) Upgrade(ctx context.Context, version string) (_ string, err error) {
	if m.NPM == nil {
		return "", errors.New("npm is required")
	}
	if version != "" && !validVersion(version) {
		return "", invalidVersion(version)
	}
	lock, err := m.updateLock()
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	r, err := m.Node.Acquire(ctx)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	if version == "" {
		version, err = m.NPM.Latest(ctx, r)
		if err != nil {
			return "", fmt.Errorf("resolve Pi version: %w", err)
		}
		if !validVersion(version) {
			return "", invalidVersion(version)
		}
	}
	current, err := m.CurrentVersion()
	if err != nil {
		return "", err
	}
	if err := m.install(ctx, r, version, current); err != nil {
		return "", err
	}
	if current != version {
		if err := m.collectUnused(current, version); err != nil {
			return "", err
		}
		if err := m.activate(ctx, version); err != nil {
			return "", err
		}
	}
	return version, nil
}

func (m *Manager) activate(ctx context.Context, version string) error {
	if m.Gate != nil {
		resume, err := m.Gate.Drain(ctx)
		if err != nil {
			return err
		}
		defer resume()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.switchCurrent(version)
}

func (m *Manager) install(ctx context.Context, r Runtime, version, current string) (err error) {
	dir := m.versionDir(version)
	ready := filepath.Join(dir, ".ready")
	if err := regular(ready); err == nil || version == current {
		if err := checkPiEntries(dir); !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lease := m.lock(version)
	ok, err := lease.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Pi version is still in use")
	}
	defer func() { err = errors.Join(err, lease.Close()) }()
	return m.rebuild(ctx, r, version, dir, ready)
}

func (m *Manager) rebuild(ctx context.Context, r Runtime, version, dir, ready string) (err error) {
	// npm may survive the installer on some platforms. Each attempt writes
	// its own directory so a surviving npm cannot modify the next version.
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, piStagePrefix)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(stage)) }()
	if m.Progress != nil {
		if _, err := fmt.Fprintf(m.Progress, "Installing Pi %s with npm...\n", version); err != nil {
			return err
		}
	}
	if err := m.NPM.Install(ctx, r, stage, version); err != nil {
		return fmt.Errorf("install Pi %s: %w", version, err)
	}
	if err := checkPiEntries(stage); err != nil {
		return fmt.Errorf("Pi %s entrypoint: %w", version, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := atomicFile(filepath.Join(stage, filepath.Base(ready)), nil); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Rename(stage, dir); err != nil {
		return err
	}
	if m.Progress != nil {
		_, err = fmt.Fprintf(m.Progress, "Installed Pi %s.\n", version)
	}
	return err
}

func (m *Manager) AcquireCurrent(ctx context.Context) (_ *Launch, err error) {
	version, lock, err := m.retainCurrent()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, lock.Close())
		}
	}()
	r, err := m.Node.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	return &Launch{Version: version, Node: r.Node, Entry: entryPath(m.versionDir(version)), runtime: r, lock: lock, manager: m}, nil
}

// SelfUpdateCommand uses the version found by Pi's own update check.
func SelfUpdateCommand() []string {
	return []string{"pih", "--upgrade-pi", "{version}"}
}
