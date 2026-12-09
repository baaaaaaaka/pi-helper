//go:build !windows

package app

import (
	"errors"
	"os"
)

func verifyPrivateDir(_ string, info os.FileInfo) error {
	if info.Mode().Perm()&077 != 0 {
		return errors.New("daemon runtime directory must be private")
	}
	return nil
}
