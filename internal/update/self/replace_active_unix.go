//go:build !windows

package self

import "os"

func replaceActiveFile(from string, to string) error {
	return os.Rename(from, to)
}
