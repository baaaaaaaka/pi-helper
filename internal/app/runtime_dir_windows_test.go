package app

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsRuntimeDirectoryIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run")
	testOK(t, makePrivateDir(path))
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	testOK(t, err)
	control, _, err := sd.Control()
	testOK(t, err)
	acl, _, err := sd.DACL()
	testOK(t, err)
	if control&windows.SE_DACL_PROTECTED == 0 || acl.AceCount != 1 {
		t.Fatalf("unexpected runtime directory ACL: %s", sd.String())
	}
}
