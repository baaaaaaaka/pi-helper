//go:build windows

package session

import (
	"os"
	"syscall"
)

func fileIdentity(f *os.File, _ os.FileInfo) (device, inode int64, err error) {
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); err != nil {
		return 0, 0, err
	}
	return int64(d.VolumeSerialNumber), int64(d.FileIndexHigh)<<32 | int64(d.FileIndexLow), nil
}
