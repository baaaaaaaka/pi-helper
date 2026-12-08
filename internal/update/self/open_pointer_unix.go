//go:build !windows

package self

import "os"

func openVersionPointerFile(path string) (*os.File, error) { return os.Open(path) }
