package app

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

const (
	snapshotInterval = 10 * time.Second
	maxSnapshotBytes = 32 << 10
)

type Mode string

const (
	LocalOnly Mode = "local"
	Standby   Mode = "standby"
	Owner     Mode = "owner"
	Stopped   Mode = "stopped"
)

type Status struct {
	Mode                          Mode
	Host, Domain                  string
	PID                           int
	Generation                    int64
	Hosts, Slots                  int
	RSSBytes                      int64
	Compatibility                 string
	Running                       int
	Queued                        int
	ReadGateUntil, WriteGateUntil time.Time
	LastRead, LastWrite           time.Time
	Workflow                      exchange.WorkflowRequest
	Teams                         TeamsDetails
}

type Snapshot struct {
	Status
	WrittenAt time.Time
}

// publisher runs in one loop. A failed write leaves the prior watermark in place.
type publisher struct {
	last  Snapshot
	write func(Snapshot) error
}

func (p *publisher) publish(now time.Time, status Status) error {
	if p.last.Status == status || (!p.last.WrittenAt.IsZero() && now.Sub(p.last.WrittenAt) < snapshotInterval) {
		return nil
	}
	next := Snapshot{Status: status, WrittenAt: now}
	if err := p.write(next); err != nil {
		return err
	}
	p.last = next
	return nil
}

func writeSnapshot(path string, snapshot Snapshot) error {
	body, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return atomicFile(path, body)
}

func atomicFile(path string, data []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".pih-*")
	if err != nil {
		return err
	}
	defer func() {
		if remove := os.Remove(f.Name()); !errors.Is(remove, os.ErrNotExist) {
			err = errors.Join(err, remove)
		}
	}()
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Rename(f.Name(), path)
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	return dir.Rename(filepath.Base(f.Name()), filepath.Base(path))
}

// Root.Open permits sharing an open snapshot during replacement on Windows.
func openSnapshot(path string) (*os.File, error) {
	if runtime.GOOS != "windows" {
		return os.Open(path)
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	f, err := dir.Open(filepath.Base(path))
	if closeErr := dir.Close(); closeErr != nil {
		if f != nil {
			closeErr = errors.Join(closeErr, f.Close())
		}
		return nil, errors.Join(err, closeErr)
	}
	return f, err
}

// ReadSnapshot reads a diagnostic projection without opening the Teams store.
func ReadSnapshot(path string) (result Snapshot, err error) {
	f, err := openSnapshot(path)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	raw, err := io.ReadAll(io.LimitReader(f, maxSnapshotBytes+1))
	if err != nil {
		return result, err
	}
	if len(raw) > maxSnapshotBytes {
		return result, errors.New("daemon snapshot exceeds size limit")
	}
	err = json.Unmarshal(raw, &result)
	return result, err
}
