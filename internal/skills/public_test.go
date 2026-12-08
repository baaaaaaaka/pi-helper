package skills_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/skills"
)

func TestLocalGitSubscriptionLifecycle(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init")
	commitSkill(t, repo, "first")

	manager, err := skills.NewManager(skills.ManagerOptions{
		ConfigDir: root, CacheDir: filepath.Join(root, "cache"), HomeDir: root,
		Now: func() time.Time { return time.Unix(1_800_000_000, 0).UTC() },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Store.Close() })
	cfg, err := config.LoadPathReadOnly(filepath.Join(root, "config.sqlite"))
	if err != nil || cfg.Version != config.CurrentVersion {
		t.Fatalf("shared config = %#v, %v", cfg, err)
	}

	source, added, err := manager.Add(t.Context(), repo, skills.AddOptions{Name: "local", Ref: "HEAD"})
	if err != nil || len(added.Installed) != 1 {
		t.Fatalf("Add = %#v, %v", added, err)
	}
	target := filepath.Join(root, ".agents", "skills", "local__example")
	if source.TargetRoot != filepath.Dir(target) || added.Installed[0].TargetPath != target {
		t.Fatalf("installed at %s, want %s", added.Installed[0].TargetPath, target)
	}
	commitSkill(t, repo, "second")
	results, err := manager.Sync(t.Context(), skills.SyncOptions{Name: source.ID})
	if err != nil || len(results) != 1 || results[0].Commit == added.Commit {
		t.Fatalf("Sync = %#v, %v", results, err)
	}
	if data, err := os.ReadFile(filepath.Join(target, "SKILL.md")); err != nil || string(data) != skillBody("second") {
		t.Fatalf("published skill = %q, %v", data, err)
	}
	if _, err := manager.Remove(t.Context(), source.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target still installed: %v", err)
	}
	if entries, err := manager.List(t.Context()); err != nil || len(entries) != 0 {
		t.Fatalf("after removal, List = %#v, %v", entries, err)
	}
}

func skillBody(body string) string {
	return "---\nname: example\ndescription: Example skill\n---\n" + body + "\n"
}

func commitSkill(t *testing.T, repo, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, "SKILL.md"), []byte(skillBody(body)), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "SKILL.md")
	git(t, repo, "commit", "-m", body)
}

func git(t *testing.T, repo string, args ...string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), "git", append([]string{
		"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=NUL",
	}, args...)...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}
