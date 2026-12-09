package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

func TestTeamsStageKeepsSelectedFile(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "report.txt")
	writePiLaunchFixture(t, name, "selected", 0o600)
	src, err := openTeamsSendFile("report.txt", root, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := src.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := os.Rename(name, filepath.Join(root, "previous.txt")); err != nil {
		t.Fatal(err)
	}
	writePiLaunchFixture(t, name, "replacement", 0o600)
	dst := filepath.Join(t.TempDir(), "report.txt")
	if err := copyTeamsSendFile(src, dst); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "selected" {
		t.Fatalf("staged content = %q, %v", data, err)
	}
}

func TestTeamsStageBoundsOfflineUploads(t *testing.T) {
	root := t.TempDir()
	anchor := filepath.Join(root, "teams")
	mail, err := exchange.Open(anchor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mail.Close(); err != nil {
			t.Error(err)
		}
	})
	src := filepath.Join(root, "report.txt")
	writePiLaunchFixture(t, src, "fixture", 0o600)
	now := time.Unix(100, 0)
	submit := func(id string) error {
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		req := engine.CLIRequest{ID: id, Op: engine.CLISendFile}
		return errors.Join(submitMailboxAttachment(mail, anchor, req, in, now), in.Close())
	}
	for at := range teamsPendingAttachments {
		if err := submit(fmt.Sprint(at)); err != nil {
			t.Fatal(err)
		}
	}
	const extra = "extra"
	if err := submit(extra); err == nil {
		t.Fatal("accepted an attachment above the staging limit")
	}
	if _, err := os.Stat(teamsStageDir(anchor, extra)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected staging directory: %v", err)
	}
	if err := mail.Complete("0", exchange.CLIResult{}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := submit(extra); err != nil {
		t.Fatalf("completed request did not free space: %v", err)
	}
}

func TestTeamsStageAcceptsInternalDirectoryLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation can require Windows developer mode")
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "reports", "report.txt")
	writePiLaunchFixture(t, name, "selected", 0o600)
	if err := os.Symlink(filepath.Dir(name), filepath.Join(dir, "internal")); err != nil {
		t.Fatal(err)
	}
	file, err := openTeamsSendFile(filepath.Join("internal", "report.txt"), dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
