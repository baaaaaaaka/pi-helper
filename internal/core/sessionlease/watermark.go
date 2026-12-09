package sessionlease

import (
	"errors"
	"os"
)

const (
	keepGenerations = 2
	reclaimBatch    = 64
)

func ensureWatermark(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

func watermark(path string) (_ uint64, err error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxGeneration {
		return 0, errors.New("sessionlease: invalid watermark")
	}
	return uint64(info.Size()), nil
}

// File length can only grow, even if an older client's write arrives late.
func advanceWatermark(path string, gen uint64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteAt([]byte{1}, int64(gen-1))
	return errors.Join(err, f.Close())
}

func commitGeneration(base string, gen uint64) error {
	head := base + ".head"
	current, err := watermark(head)
	if err != nil {
		return err
	}
	// Reopen the stable inode after linking. A client with a stale
	// directory view may recreate a retired name but cannot use it.
	if gen <= current {
		return errors.Join(ErrBusy, removeGeneration(base, gen))
	}
	if err := advanceWatermark(head, gen); err != nil {
		return err
	}
	if gen <= keepGenerations {
		return nil
	}
	return reclaimGenerations(base, gen-keepGenerations)
}

func reclaimGenerations(base string, through uint64) error {
	gc := base + ".gc"
	cursor, err := watermark(gc)
	if err != nil {
		return err
	}
	limit := min(through, cursor+reclaimBatch)
	for n := cursor + 1; n <= limit; n++ {
		if err := removeGeneration(base, n); err != nil {
			return err
		}
	}
	if limit > cursor {
		return advanceWatermark(gc, limit)
	}
	return nil
}

func removeGeneration(base string, gen uint64) error {
	err := os.Remove(generationFile(base, gen))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
