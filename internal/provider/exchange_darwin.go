package provider

import "golang.org/x/sys/unix"

func exchangeModels(source, target string) error {
	return unix.RenamexNp(source, target, unix.RENAME_SWAP)
}

func displacedFile(source string) string { return source }
