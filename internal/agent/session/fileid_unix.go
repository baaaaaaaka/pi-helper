//go:build !windows

package session

import (
	"errors"
	"os"
	"syscall"
)

func fileIdentity(_ *os.File, st os.FileInfo) (device, inode int64, err error) {
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return int64(sys.Dev), int64(sys.Ino), nil
	}
	return 0, 0, errors.New("session: stat did not provide a device and inode")
}
