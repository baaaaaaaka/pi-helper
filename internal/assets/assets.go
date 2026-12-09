package assets

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
)

const (
	maxAssetSize = 16 << 30
	maxSources   = 16
)

type Kind string

const (
	Network     Kind = "network"
	Checksum    Kind = "checksum"
	Disk        Kind = "disk"
	Unsupported Kind = "unsupported"
)

type Error struct {
	Kind Kind
	Op   string
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s: %v", e.Kind, e.Op, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

type Format string

const (
	FormatFile  Format = "file"
	FormatTarGz Format = "tar.gz"
	FormatTarXZ Format = "tar.xz"
	FormatZip   Format = "zip"
)

type Asset struct {
	URL     string
	Mirrors []string
	SHA256  string
	Size    int64
	Format  Format
}

func (a Asset) ID() string { return strings.ToLower(a.SHA256) + "-" + string(a.Format) }

func (a Asset) sources() ([]string, error) {
	if !validID(a.ID()) || a.Size <= 0 || a.Size > maxAssetSize || len(a.Mirrors) >= maxSources {
		return nil, errors.New("invalid asset pin")
	}
	sources := append([]string{a.URL}, a.Mirrors...)
	for _, source := range sources {
		u, err := url.Parse(source)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return nil, errors.New("invalid asset source")
		}
	}
	return sources, nil
}

func validID(id string) bool {
	hash, format, _ := strings.Cut(id, "-")
	if len(hash) != 64 || hash != strings.ToLower(hash) {
		return false
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return false
	}
	switch Format(format) {
	case FormatFile, FormatTarGz, FormatTarXZ, FormatZip:
		return true
	}
	return false
}

type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

type Manager struct {
	root   string
	client HTTPClient
	output io.Writer
	name   string
}

func New(root string, client HTTPClient) *Manager {
	return &Manager{root: root, client: client}
}

type Reference struct {
	Path string
	lock *flock.Flock
}

func (r *Reference) Close() error { return r.lock.Close() }

// Acquire retains the installation until Close, including across managers and processes.
func (m *Manager) Acquire(ctx context.Context, a Asset) (_ *Reference, err error) {
	sources, err := a.sources()
	if err != nil {
		return nil, &Error{Unsupported, "asset pin", err}
	}
	if m.root == "" || m.client == nil {
		return nil, &Error{Unsupported, "asset manager", errors.New("root and HTTP client are required")}
	}
	if err := ctx.Err(); err != nil {
		return nil, &Error{Network, "acquire", err}
	}
	id := a.ID()
	ref, err := m.acquire(ctx, a, sources, id)
	if !errors.Is(err, errExtraction) {
		return ref, err
	}
	if repairErr := m.recycleExtraction(ctx, a); repairErr != nil {
		return nil, errors.Join(err, repairErr)
	}
	return m.acquire(ctx, a, sources, id)
}

func (m *Manager) acquire(ctx context.Context, a Asset, sources []string, id string) (_ *Reference, err error) {
	lock, err := m.lock(id)
	if err != nil {
		return nil, err
	}
	ok, err := lock.TryRLock()
	if err != nil || !ok {
		return nil, &Error{Disk, "retain asset", errors.Join(err, errBusy)}
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, lock.Close())
		}
	}()
	dir := filepath.Join(m.root, "objects", id)
	if err := m.ensure(ctx, a, sources, dir); err != nil {
		return nil, err
	}
	return &Reference{Path: filepath.Join(dir, a.filename()), lock: lock}, nil
}

func (a Asset) filename() string {
	if a.Format == FormatFile {
		return "payload"
	}
	return "files"
}

var errBusy = errors.New("asset is being collected")

func (m *Manager) lock(id string) (*flock.Flock, error) {
	dir := filepath.Join(m.root, "locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, &Error{Disk, "create lock directory", err}
	}
	name := filepath.Join(dir, id)
	flags := os.O_RDWR
	if _, err := os.Stat(name); errors.Is(err, os.ErrNotExist) {
		flags |= os.O_CREATE
	} else if err != nil {
		return nil, &Error{Disk, "inspect lock file", err}
	}
	return flock.New(name, flock.SetFlag(flags)), nil
}
