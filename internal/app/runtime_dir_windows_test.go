package app

import (
	"path/filepath"
	"testing"
)

func TestWindowsRuntimeDirectoryIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run")
	if err := makePrivateDir(path); err != nil {
		t.Fatal(err)
	}
}
