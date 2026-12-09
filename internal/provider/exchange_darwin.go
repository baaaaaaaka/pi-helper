package provider

import (
	"errors"
	"golang.org/x/sys/unix"
)

func exchangeModels(source, target string) error {
	err := unix.RenamexNp(source, target, unix.RENAME_SWAP)
	if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) {
		return errors.Join(errors.ErrUnsupported, err)
	}
	return err
}

func displacedFile(source string) string { return source }
