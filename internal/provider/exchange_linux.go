package provider

import "golang.org/x/sys/unix"

func exchangeModels(source, target string) error {
	return unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, target, unix.RENAME_EXCHANGE)
}

func displacedFile(source string) string { return source }
