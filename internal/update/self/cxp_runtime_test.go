package self

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNormalizeVersion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{in: "0.1.13", want: "v0.1.13", ok: true},
		{in: "v0.1.13-rc.28 (commit)", want: "v0.1.13-rc.28", ok: true},
		{in: "dev", ok: false},
		{in: "../escape", ok: false},
	} {
		got, ok := NormalizeVersion(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("NormalizeVersion(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestInstallVersionRejectsDifferentImmutableContent(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), ".pih-runtime")
	first := filepath.Join(t.TempDir(), "first")
	second := filepath.Join(t.TempDir(), "second")
	writeExecutable(t, first, "first")
	writeExecutable(t, second, "second")
	store := Store{Root: root, GOOS: runtime.GOOS}
	if _, err := store.Install(t.Context(), first, "v1.2.3", acceptRuntime); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Install(t.Context(), second, "v1.2.3", acceptRuntime); err == nil {
		t.Fatal("expected immutable version conflict")
	}
}

func acceptRuntime(context.Context, Runtime) error { return nil }

func writeExecutable(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0700); err != nil {
		t.Fatal(err)
	}
}
