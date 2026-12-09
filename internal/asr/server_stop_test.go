package asr

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type expiredStopTimer struct{}

func (expiredStopTimer) Stop() bool               { return false }
func (expiredStopTimer) Reset(time.Duration) bool { return false }

func TestStopTimeoutRetainsServerForCleanup(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := &llamaServer{
		proc: &proc{cmd: &exec.Cmd{}}, client: &http.Client{},
		exited: make(chan struct{}), keyFile: keyFile,
		after: func(_ time.Duration, fn func()) timer {
			fn()
			return expiredStopTimer{}
		},
	}
	m := &Managed{srv: srv}
	if err := m.stopServerLocked(); err == nil || m.srv != srv {
		t.Fatalf("stop timeout discarded server: retained=%t, err=%v", m.srv == srv, err)
	}
	close(srv.exited)
	if err := m.stopServerLocked(); err != nil || m.srv != nil {
		t.Fatalf("retry cleanup: retained=%t, err=%v", m.srv != nil, err)
	}
}
