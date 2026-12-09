// Package sessionlease coordinates exclusive writes to pi session files.
package sessionlease

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

// ErrBusy means another holder has the write lease.
var ErrBusy = errors.New("sessionlease: write lease is held")

// Manager uses the pi session root shared by all hosts and profiles.
type Manager struct {
	root  string
	dir   string
	self  lease.Ident
	clock func() time.Time
}

func New(sessionRoot string, self lease.Ident, clock func() time.Time) (*Manager, error) {
	if !filepath.IsAbs(sessionRoot) {
		return nil, errors.New("sessionlease: session root must be absolute")
	}
	if self.Host == "" || self.PID <= 0 || clock == nil {
		return nil, errors.New("sessionlease: process identity and clock are required")
	}
	return &Manager{root: sessionRoot, dir: filepath.Join(sessionRoot, ".pih-locks"), self: self, clock: clock}, nil
}

type keyKind string

const (
	idKey   keyKind = "id"
	pathKey keyKind = "path"
)

func (m *Manager) keyFile(key string) (string, keyKind, error) {
	kind := idKey
	if filepath.IsAbs(key) {
		kind, key = pathKey, pathKeyValue(m.root, key)
	} else if key == "" || filepath.VolumeName(key) != "" || strings.ContainsAny(key, "/\\") {
		return "", "", fmt.Errorf("sessionlease: invalid key %q", key)
	}
	if strings.ContainsRune(key, 0) {
		return "", "", errors.New("sessionlease: NUL in key")
	}
	return m.leaseBase(kind, key), kind, nil
}

func (m *Manager) leaseBase(kind keyKind, key string) string {
	return filepath.Join(m.dir, fmt.Sprintf("%s-%x.lease", kind, sha256.Sum256([]byte(key))))
}

// SessionKey distinguishes files that share a Pi ID across projects.
func SessionKey(root, path, id string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(pathKeyValue(root, path)+"\x00"+id)))
}

func pathKeyValue(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(filepath.Clean(path))
}

// Acquire grants write access to a session ID or a normalized absolute path.
func (m *Manager) Acquire(key string) (*Holder, error) {
	path, kind, err := m.keyFile(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return nil, err
	}
	if err := ensureWatermark(path + ".head"); err != nil {
		return nil, err
	}
	current, gen, err := currentSnapshot(path)
	if err != nil {
		return nil, err
	}
	if current.State == Held && !m.WriterGone(current) {
		return nil, ErrBusy
	}
	if gen == maxGeneration {
		return nil, errors.New("sessionlease: generation limit reached")
	}
	file := generationFile(path, gen+1)
	if err := m.publish(file); err != nil {
		return nil, err
	}
	if err := commitGeneration(path, gen+1); err != nil {
		return nil, errors.Join(err, release(file))
	}
	return &Holder{manager: m, file: file, kind: kind}, nil
}

// WriterGone uses the current process table only with a matching kernel
// and PID namespace. Another boot with the same hostname is ambiguous.
func (m *Manager) WriterGone(s Snapshot) bool {
	if s.State != Held {
		return true
	}
	if m.self.Boot == "" || m.self.Boot != s.Owner.Boot ||
		m.self.PIDNS != s.Owner.PIDNS || (runtime.GOOS == "linux" && m.self.PIDNS == "") {
		return false
	}
	self := m.self
	if self.PIDNS != "" {
		self.Host = s.Owner.Host
	}
	return lease.ProcessGone(self, s.Owner, s.ClaimedAt)
}

// Inspect reports the write lease observed for key without changing it.
func (m *Manager) Inspect(key string) (Snapshot, error) {
	path, _, err := m.keyFile(key)
	if err != nil {
		return Snapshot{}, err
	}
	s, _, err := currentSnapshot(path)
	return s, err
}

// Holder represents one generation of write access.
type Holder struct {
	manager *Manager
	file    string
	kind    keyKind
	mu      sync.Mutex
}

// Promote acquires an ID lease while retaining the path lease. Release the
// path holder after publishing the session header. Keep the returned ID holder
// until writing to the session has stopped.
func (h *Holder) Promote(id string) (*Holder, error) {
	if h.kind != pathKey || filepath.IsAbs(id) {
		return nil, errors.New("sessionlease: promotion requires a path holder and an ID key")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	current, err := readSnapshot(h.file)
	if err != nil {
		return nil, err
	}
	if current.State != Held {
		return nil, lease.ErrReleased
	}
	return h.manager.Acquire(id)
}

// Release relinquishes write access after the caller has finished writing.
func (h *Holder) Release() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return release(h.file)
}

// State describes the latest visible generation.
type State byte

const (
	Available State = iota
	Held
	Released
)

// Snapshot describes a generation observed by Inspect. Available has no owner.
type Snapshot struct {
	State     State
	Owner     lease.Ident
	ClaimedAt time.Time
	file      string
}

// Release releases exactly the generation observed by Inspect. The caller
// must first confirm that its writer has stopped and cannot resume.
func (s Snapshot) Release() error {
	if s.file == "" {
		return nil
	}
	return release(s.file)
}
