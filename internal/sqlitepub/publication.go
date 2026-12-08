// Package sqlitepub manages the immutable publication marker of a SQLite database.
package sqlitepub

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const Magic = "PIH-SQLITE-1\n"

func Inspect(path string) (os.FileInfo, error) {
	sealed, err := Exists(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if sealed && os.IsNotExist(err) {
		return nil, fmt.Errorf("published SQLite database is missing: %s", path)
	}
	if sealed && err == nil && info.Size() == 0 {
		return nil, fmt.Errorf("published SQLite database is empty: %s", path)
	}
	// SQLite accepts some short, nonempty files as empty databases. They are
	// corrupt native state, not a fresh install or a failed schema transaction.
	if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		f, openErr := openSharedReadFile(path)
		if openErr != nil {
			return nil, openErr
		}
		var header [16]byte
		_, readErr := io.ReadFull(f, header[:])
		if err := errors.Join(readErr, f.Close()); err != nil {
			return nil, fmt.Errorf("read SQLite header %s: %w", path, err)
		}
		if string(header[:]) != "SQLite format 3\x00" {
			return nil, fmt.Errorf("invalid SQLite database header: %s", path)
		}
	}
	return info, err
}
func Exists(path string) (bool, error) {
	marker := path + ".published"
	info, err := os.Lstat(marker)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(len(Magic)) {
		return false, fmt.Errorf("invalid SQLite publication marker: %s", marker)
	}
	f, err := os.Open(marker)
	if err != nil {
		return false, err
	}
	var b [len(Magic)]byte
	_, readErr := io.ReadFull(f, b[:])
	if err = errors.Join(readErr, f.Close()); err != nil {
		return false, err
	}
	if string(b[:]) != Magic {
		return false, fmt.Errorf("invalid SQLite publication marker: %s", marker)
	}
	return true, nil
}

// Seal prevents missing published state from returning as a fresh database.
func Seal(path string) (err error) {
	sealed, err := Exists(path)
	if err != nil || sealed {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".sqlite-published-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { err = errors.Join(err, os.Remove(tmp)) }()
	if _, err = f.WriteString(Magic); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Link(tmp, path+".published"); err != nil {
		if !os.IsExist(err) {
			return err
		}
		if published, err := Exists(path); err != nil || !published {
			return errors.Join(err, fmt.Errorf("could not verify competing SQLite publication: %s", path))
		}
	}
	return syncPublicationDirectory(dir)
}
