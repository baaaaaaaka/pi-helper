package pi

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
	"golang.org/x/mod/semver"
)

var errUpdateBusy = errors.New("Pi update or collection in progress")

const (
	maxVersionLen = 128
	maxVersions   = 1024
	piStagePrefix = ".install-"
)

func validVersion(version string) bool {
	v := "v" + version
	return len(version) <= maxVersionLen && semver.Canonical(v) == v
}

func invalidVersion(version string) error { return fmt.Errorf("invalid Pi version %q", version) }

func (m *Manager) versionDir(version string) string {
	return filepath.Join(m.Root, "versions", version)
}

func entryPath(dir string) string {
	return filepath.Join(dir, "node_modules", filepath.FromSlash(packageName), "dist", "bundle", "cli.js")
}

func checkPiEntries(dir string) error {
	cli := entryPath(dir)
	if err := regular(cli); err != nil {
		return err
	}
	return regular(filepath.Join(filepath.Dir(filepath.Dir(cli)), "index.js"))
}

func regular(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	return nil
}

func (m *Manager) lock(name string) *flock.Flock {
	return flock.New(filepath.Join(m.Root, "locks", name), flock.SetFlag(os.O_CREATE|os.O_RDWR))
}

func (m *Manager) initLocks() error {
	if m.Root == "" {
		return errors.New("Pi root is required")
	}
	return os.MkdirAll(filepath.Join(m.Root, "locks"), 0700)
}

func (m *Manager) updateLock() (*flock.Flock, error) {
	if err := m.initLocks(); err != nil {
		return nil, err
	}
	l := m.lock(".update")
	ok, err := l.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errUpdateBusy
	}
	return l, nil
}

func (m *Manager) retainCurrent() (_ string, _ *flock.Flock, err error) {
	if err := m.initLocks(); err != nil {
		return "", nil, err
	}
	state := m.lock(".current")
	ok, err := state.TryRLock()
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, errors.New("Pi current version is being switched")
	}
	defer func() {
		if state != nil {
			err = errors.Join(err, state.Close())
		}
	}()
	version, err := m.CurrentVersion()
	if err != nil {
		return "", nil, err
	}
	if version == "" {
		return "", nil, os.ErrNotExist
	}
	l := m.lock(version)
	ok, err = l.TryRLock()
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, errors.New("Pi version is being collected")
	}
	if err := checkPiEntries(m.versionDir(version)); err != nil {
		return "", nil, errors.Join(err, l.Close())
	}
	// Close the pointer lock before transferring ownership of the version lock.
	if err := state.Close(); err != nil {
		return "", nil, errors.Join(err, l.Close())
	}
	state = nil
	return version, l, nil
}

// CurrentVersion reads the installed version even if its entry needs repair.
func (m *Manager) CurrentVersion() (string, error) {
	f, err := os.Open(filepath.Join(m.Root, "current"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, maxVersionLen+2))
	if err := errors.Join(readErr, f.Close()); err != nil {
		return "", err
	}
	v := strings.TrimSuffix(string(data), "\n")
	if !validVersion(v) {
		return "", invalidVersion(v)
	}
	return v, nil
}

func (m *Manager) switchCurrent(version string) (err error) {
	l := m.lock(".current")
	ok, err := l.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Pi current version is being acquired")
	}
	defer func() { err = errors.Join(err, l.Close()) }()
	return atomicFile(filepath.Join(m.Root, "current"), []byte(version+"\n"))
}

func atomicFile(path string, data []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".publish-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Collect preserves current and each version held by a Launch.
func (m *Manager) Collect() (err error) {
	l, err := m.updateLock()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, l.Close()) }()
	current, err := m.CurrentVersion()
	if err != nil {
		return err
	}
	return m.collectUnused(current, "")
}

func (m *Manager) collectUnused(current, candidate string) error {
	versions, err := os.Open(filepath.Join(m.Root, "versions"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, readErr := versions.ReadDir(maxVersions + 1)
	if errors.Is(readErr, io.EOF) {
		readErr = nil
	}
	if err := errors.Join(readErr, versions.Close()); err != nil {
		return err
	}
	if len(entries) > maxVersions {
		return fmt.Errorf("Pi version count exceeds %d", maxVersions)
	}
	for _, entry := range entries {
		v := entry.Name()
		if !entry.IsDir() || current == v || candidate == v {
			continue
		}
		if strings.HasPrefix(v, piStagePrefix) {
			// The update lock excludes a publisher. An orphan can write only here.
			if err := os.RemoveAll(filepath.Join(versions.Name(), v)); err != nil {
				return err
			}
			continue
		}
		if !validVersion(v) {
			continue
		}
		if err := m.collectVersion(v); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) collectReleased(version string) (err error) {
	l, err := m.updateLock()
	if errors.Is(err, errUpdateBusy) {
		// An upgrade under this lock makes its own pass over old versions.
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, l.Close()) }()
	current, err := m.CurrentVersion()
	if err != nil || current == version {
		return err
	}
	return m.collectVersion(version)
}

func (m *Manager) collectVersion(version string) error {
	l := m.lock(version)
	ok, err := l.TryLock()
	if err != nil || !ok {
		return err
	}
	return errors.Join(os.RemoveAll(m.versionDir(version)), l.Close())
}
