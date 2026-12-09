package assets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const maxObjects = 4096

func (m *Manager) ensure(ctx context.Context, a Asset, sources []string, dir string) (err error) {
	if err := inspect(dir, a); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	work := filepath.Join(m.root, "work", a.ID())
	if err := os.MkdirAll(work, 0700); err != nil {
		return &Error{Disk, "create work directory", err}
	}
	stage, err := os.MkdirTemp(work, "partial-")
	if err != nil {
		return &Error{Disk, "create private stage", err}
	}
	defer func() {
		if cleanErr := os.RemoveAll(stage); cleanErr != nil {
			err = errors.Join(err, &Error{Disk, "remove private stage", cleanErr})
		}
	}()
	part := filepath.Join(stage, "payload")
	resume := filepath.Join(work, "resume")
	// Rename transfers ownership of an inactive prefix. Active writers
	// have separate directories, even when two hosts download the same pin.
	if err := os.Rename(resume, part); err != nil && !errors.Is(err, os.ErrNotExist) {
		return &Error{Disk, "claim partial", err}
	}
	if err := m.downloadTo(ctx, a, sources, part); err != nil {
		if KindOf(err) == Network {
			if saveErr := os.Rename(part, resume); saveErr != nil && !errors.Is(saveErr, os.ErrNotExist) {
				return errors.Join(err, &Error{Disk, "save partial", saveErr})
			}
		}
		return err
	}
	return m.publishVerified(ctx, a, part, stage, dir)
}

func (m *Manager) publishVerified(ctx context.Context, a Asset, part, stage, dir string) error {
	if err := syncFile(part); err != nil {
		return &Error{Disk, "sync verified payload", err}
	}
	if a.Format != FormatFile {
		if err := m.report("Extracting %s..."); err != nil {
			return err
		}
	}
	if err := unpack(ctx, a.Format, part, filepath.Join(stage, "files")); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return &Error{Network, "publish asset", err}
	}
	if err := publish(stage, dir, a); err != nil {
		return err
	}
	if err := m.report("Installed %s."); err != nil {
		return err
	}
	return nil
}

func inspect(dir string, a Asset) error {
	st, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		return &Error{Disk, "read install directory", err}
	}
	if !st.IsDir() {
		return &Error{Checksum, "invalid published directory", errBadPin}
	}
	payload := filepath.Join(dir, "payload")
	if err := verifyFile(payload, a); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Error{Checksum, "missing published payload", errBadPin}
		}
		return err
	}
	if a.Format == FormatFile {
		return nil
	}
	st, err = os.Lstat(filepath.Join(dir, a.filename()))
	switch {
	case errors.Is(err, os.ErrNotExist) || (err == nil && !st.IsDir()):
		return &Error{Checksum, "missing published files", errBadPin}
	case err != nil:
		return &Error{Disk, "read published files", err}
	default:
		return nil
	}
}

func syncFile(file string) error {
	f, err := os.OpenFile(file, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func publish(stage, dir string, a Asset) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return &Error{Disk, "create objects directory", err}
	}
	if err := os.Rename(stage, dir); err != nil {
		if verifyErr := inspect(dir, a); verifyErr != nil {
			return &Error{Disk, "publish asset", errors.Join(err, verifyErr)}
		}
	}
	return nil
}

// Collect preserves the supplied pins and all open references.
func (m *Manager) Collect(keep []string) error {
	if m.root == "" || len(keep) > maxObjects {
		return &Error{Unsupported, "collect assets", errors.New("invalid root or keep set")}
	}
	retained := make(map[string]struct{}, len(keep))
	for _, id := range keep {
		retained[id] = struct{}{}
	}
	// Every published object has a work directory. The same pass also
	// sees interrupted installs and resumable prefixes for removed pins.
	entries, err := objects(filepath.Join(m.root, "work"))
	if err != nil {
		return &Error{Disk, "list asset work", err}
	}
	for _, entry := range entries {
		id := entry.Name()
		if _, ok := retained[id]; ok || !entry.IsDir() || !validID(id) {
			continue
		}
		if err := m.remove(id); err != nil {
			return err
		}
	}
	return nil
}

func objects(dir string) ([]os.DirEntry, error) {
	f, err := os.Open(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := f.ReadDir(maxObjects + 1)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if len(entries) > maxObjects {
		err = fmt.Errorf("object count exceeds %d", maxObjects)
	}
	return entries, errors.Join(err, f.Close())
}

func (m *Manager) remove(id string) error {
	lock, err := m.lock(id)
	if err != nil {
		return err
	}
	ok, err := lock.TryLock()
	if err != nil {
		return &Error{Disk, "lock object for collection", err}
	}
	if !ok {
		return nil
	}
	if err := errors.Join(m.unpublish(id), lock.Close()); err != nil {
		return &Error{Disk, "collect object", err}
	}
	return nil
}

func (m *Manager) unpublish(id string) error {
	work := filepath.Join(m.root, "work", id)
	aside := filepath.Join(work, "discard")
	if err := os.RemoveAll(aside); err != nil {
		return err
	}
	dir := filepath.Join(m.root, "objects", id)
	// A crash during deletion must not leave a partly removed object visible.
	if err := os.Rename(dir, aside); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(work)
}
