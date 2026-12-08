package secrets_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/secrets"
)

func TestCrossProcessWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets")
	workers := make([]*exec.Cmd, 0, 2)
	gates := make([]io.WriteCloser, 0, 2)
	defer func() {
		for _, gate := range gates {
			_ = gate.Close()
		}
		for _, worker := range workers {
			if worker.ProcessState == nil {
				_ = worker.Wait()
			}
		}
	}()
	for _, name := range []string{"one", "two"} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWriteChild$")
		cmd.Env = append(os.Environ(), "PIH_M16_TEST_SECRET_FILE="+path, "PIH_M16_TEST_SECRET_NAME="+name, "GORACE=atexit_sleep_ms=0")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		gate, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		gates = append(gates, gate)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		workers = append(workers, cmd)
	}
	for _, gate := range gates {
		if err := gate.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, worker := range workers {
		if err := worker.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	allow := func(context.Context, string) error { return nil }
	store := secrets.New(path)
	for _, name := range []string{"one", "two"} {
		if key, err := store.Get(t.Context(), name, allow); err != nil || key != name {
			t.Fatalf("missing child write %s: %v", name, err)
		}
	}
}

func TestWriteChild(t *testing.T) {
	path := os.Getenv("PIH_M16_TEST_SECRET_FILE")
	if path == "" {
		return
	}
	if _, err := os.Stdin.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("write barrier: %v", err)
	}
	name := os.Getenv("PIH_M16_TEST_SECRET_NAME")
	if err := secrets.New(path).Put(t.Context(), name, name); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentStoresAndAuthorization(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "secrets")
	a, b := secrets.New(path), secrets.New(path)
	var workers sync.WaitGroup
	for name, store := range map[string]*secrets.Store{"one": a, "two": b} {
		workers.Go(func() {
			if err := store.Put(ctx, name, "value-"+name); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	allow := func(context.Context, string) error { return nil }
	for _, name := range []string{"one", "two"} {
		if got, err := a.Get(ctx, name, allow); got != "value-"+name || err != nil {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
	}
	denied := errors.New("denied")
	if got, err := a.Get(ctx, "one", func(context.Context, string) error { return denied }); got != "" || !errors.Is(err, denied) {
		t.Fatalf("key returned without approval: %v", err)
	}
}
