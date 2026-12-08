//go:build !windows

package sqlitepub

import (
	"errors"
	"os"
)

func syncPublicationDirectory(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func openSharedReadFile(path string) (*os.File, error) { return os.Open(path) }
