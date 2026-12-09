package assets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
)

const maxObjects = 4096

var errExtraction = errors.New("published extraction differs from verified archive")

func (m *Manager) ensure(ctx context.Context, a Asset, sources []string, dir string) (err error) {
	if err := inspect(ctx, dir, a); err != os.ErrNotExist {
		return err
	}
	work := filepath.Join(m.root, "work", a.ID())
	if err := os.MkdirAll(work, 0700); err != nil {
		return &Error{Disk, "create work directory", err}
	}
	stage, releaseStage, err := privateStage(work, m.writers(a.ID()))
	if err != nil {
		return &Error{Disk, "create private stage", err}
	}
	defer func() {
		if cleanErr := errors.Join(os.RemoveAll(stage), releaseStage()); cleanErr != nil {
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

const writerPrefix = "writer-"

func privateStage(work, writers string) (string, func() error, error) {
	if err := pruneInactiveWriters(work, writers); err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(writers, 0o700); err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp(writers, writerPrefix)
	if err != nil {
		return "", nil, err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		return "", nil, errors.Join(err, os.Remove(name))
	}
	lock := flock.New(name, flock.SetFlag(os.O_RDWR))
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return "", nil, errors.Join(err, errBusy, lock.Close(), os.Remove(name))
	}
	release := func() error { return errors.Join(lock.Close(), removeIfPresent(name)) }
	stage := filepath.Join(work, "partial-"+filepath.Base(name))
	if err := os.Mkdir(stage, 0o700); err != nil {
		return "", nil, errors.Join(err, release())
	}
	return stage, release, nil
}

func pruneInactiveWriters(work, writers string) error {
	entries, err := objects(work)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "partial-"+writerPrefix) {
			stage := filepath.Join(work, entry.Name())
			name := filepath.Join(writers, strings.TrimPrefix(entry.Name(), "partial-"))
			if err := pruneWriter(stage, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) writers(id string) string { return filepath.Join(m.root, "writers", id) }

func pruneWriter(stage, name string) error {
	lock := flock.New(name, flock.SetFlag(os.O_RDWR))
	ok, err := lock.TryLock()
	if errors.Is(err, os.ErrNotExist) {
		return os.RemoveAll(stage)
	}
	if err != nil || !ok {
		return err
	}
	return errors.Join(os.RemoveAll(stage), lock.Close(), removeIfPresent(name))
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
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
	if err := publish(ctx, stage, dir, a); err != nil {
		return err
	}
	if err := m.report("Installed %s."); err != nil {
		return err
	}
	return nil
}

func inspect(ctx context.Context, dir string, a Asset) error {
	st, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return os.ErrNotExist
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
	files := filepath.Join(dir, a.filename())
	st, err = os.Lstat(files)
	switch {
	case errors.Is(err, os.ErrNotExist) || (err == nil && !st.IsDir()):
		return &Error{Checksum, "missing published files", errExtraction}
	case err != nil:
		return &Error{Disk, "read published files", err}
	default:
		if err := verifyExtraction(ctx, a.Format, payload, files); KindOf(err) == Checksum {
			return errors.Join(err, errExtraction)
		} else {
			return err
		}
	}
}

func (m *Manager) recycleExtraction(ctx context.Context, a Asset) (err error) {
	id := a.ID()
	lock, err := m.lock(id)
	if err != nil {
		return err
	}
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return &Error{Disk, "repair published files", errors.Join(err, errBusy)}
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	dir := filepath.Join(m.root, "objects", id)
	if err := inspect(ctx, dir, a); !errors.Is(err, errExtraction) {
		if err == os.ErrNotExist {
			return nil
		}
		return err
	}
	work := filepath.Join(m.root, "work", id)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	// Keep the verified payload available even after the invalid extraction
	// has been moved out of the objects directory.
	if err := saveRepairPayload(filepath.Join(dir, "payload"), work); err != nil {
		return err
	}
	discard := filepath.Join(work, "discard")
	if err := os.RemoveAll(discard); err != nil {
		return err
	}
	if err := os.Rename(dir, discard); err != nil {
		return err
	}
	return os.RemoveAll(discard)
}

func saveRepairPayload(payload, work string) error {
	staged := filepath.Join(work, "repair-payload")
	if err := removeIfPresent(staged); err != nil {
		return err
	}
	if err := os.Link(payload, staged); err != nil {
		return err
	}
	return os.Rename(staged, filepath.Join(work, "resume"))
}

func syncFile(file string) error {
	f, err := os.OpenFile(file, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func publish(ctx context.Context, stage, dir string, a Asset) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return &Error{Disk, "create objects directory", err}
	}
	if err := os.Rename(stage, dir); err != nil {
		if verifyErr := inspect(ctx, dir, a); verifyErr != nil {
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
		if !entry.IsDir() || !validID(id) {
			continue
		}
		if _, ok := retained[id]; ok {
			lock, err := m.lock(id)
			if err != nil {
				return err
			}
			if err := m.pruneAbandoned(lock, id); err != nil {
				return err
			}
			continue
		}
		if err := m.remove(id); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) pruneAbandoned(lock *flock.Flock, id string) (err error) {
	ok, err := lock.TryLock()
	if err != nil {
		return &Error{Disk, "lock abandoned stages", err}
	}
	if !ok {
		return nil
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	work := filepath.Join(m.root, "work", id)
	entries, err := objects(work)
	if err != nil {
		return &Error{Disk, "list abandoned stages", err}
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "partial-") {
			if err := os.RemoveAll(filepath.Join(work, entry.Name())); err != nil {
				return &Error{Disk, "remove abandoned stage", err}
			}
		}
	}
	if err := os.RemoveAll(m.writers(id)); err != nil {
		return &Error{Disk, "remove abandoned stage markers", err}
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
	return errors.Join(os.RemoveAll(work), os.RemoveAll(m.writers(id)))
}
