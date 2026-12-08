package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestMirrorWatchSchedulesOnlyChangedPath(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "one.jsonl"), filepath.Join(dir, "two.jsonl")}
	m := &mirrorState{files: make(map[string]*mirrorFile), watch: openMirrorWatch()}
	defer m.watch.close()
	for i, path := range paths {
		if err := os.WriteFile(path, []byte("first\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, watched := m.watch.stat(path); !watched {
			t.Skip("inotify unavailable on the test filesystem")
		}
		m.files[path] = &mirrorFile{src: store.TranscriptSource{Path: path, ConvID: int64(i + 1)},
			nextStat: now.Add(mirrorWatchSweep)}
	}
	e := &Engine{mirror: m}
	e.initMirrorSchedule()
	if err := os.WriteFile(paths[1], []byte("second\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.watch.poll(m, now)
	got, _ := m.takeDue(now)
	if got != m.files[paths[1]] {
		t.Fatalf("got %v, want %s ready", got, paths[1])
	}
	if other, _ := m.takeDue(now); other != nil {
		t.Fatalf("unchanged path ready: %s", other.src.Path)
	}
	symlink := filepath.Join(dir, "symbolic.jsonl")
	if err := os.Symlink(paths[0], symlink); err != nil {
		t.Fatal(err)
	}
	if _, watched := m.watch.stat(symlink); watched {
		t.Fatal("parent watcher cannot track writes to a symlink target")
	}
}
