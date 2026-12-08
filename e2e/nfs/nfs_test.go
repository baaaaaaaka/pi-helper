//go:build linux

package nfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"golang.org/x/sys/unix"
)

const stale = 3 * time.Second

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func scenario(t *testing.T) (root, role string) {
	t.Helper()
	root, role = os.Getenv("PIH_NFS_ROOT"), os.Getenv("PIH_NFS_ROLE")
	if root == "" && role == "" {
		t.Skip("NFS container entry point. Run e2e/nfs/run.sh.")
	}
	if !filepath.IsAbs(root) || role == "" {
		t.Fatal("PIH_NFS_ROOT and PIH_NFS_ROLE are required")
	}
	check(t, os.MkdirAll(root, 0700))
	var fs unix.Statfs_t
	check(t, unix.Statfs(root, &fs))
	if fs.Type != unix.NFS_SUPER_MAGIC {
		t.Fatalf("%s: filesystem %#x, want NFS", root, fs.Type)
	}
	return root, role
}

func identity(t *testing.T) lease.Ident {
	t.Helper()
	host, err := os.Hostname()
	check(t, err)
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	check(t, err)
	return lease.Local(host, strings.TrimSpace(string(boot)))
}

func takeLease(t *testing.T, anchor string) *lease.Holder {
	t.Helper()
	h, err := lease.Acquire(t.Context(), lease.Config{
		Anchor: anchor, Self: identity(t), Timing: lease.Scaled(stale), Wait: true,
	})
	check(t, err)
	t.Cleanup(func() { check(t, h.Release()) })
	check(t, h.WaitQuiet(t.Context()))
	return h
}

func recordEffect(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	check(t, err)
	_, err = f.WriteString(content)
	check(t, errors.Join(err, f.Sync(), f.Close()))
}
