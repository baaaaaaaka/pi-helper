package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
	"github.com/baaaaaaaka/pi-helper/internal/local/hostctl"
)

func TestTerminalReportsRemoteOwnerAfterHostExit(t *testing.T) {
	now := func() time.Time { return time.Unix(100, 0) }
	local := lease.Ident{Host: "host-b", PID: 2}
	h := hostPool{cfg: Config{AgentDir: t.TempDir(), Now: now}, self: local}
	var err error
	h.ctl, err = hostctl.New(hostctl.Config{
		MaxHosts: 1, MemoryBudget: 1, PeakRSS: 1, Now: now,
		Start: func(context.Context, string) (hostctl.Host, error) {
			return nil, hostctl.ErrHostExited
		},
		ReportCrash: func(hostctl.Crash) { t.Error("unexpected crash report") },
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.cfg.AgentDir, "session.jsonl")
	header, err := json.Marshal(sessionHeader{Type: "session", ID: "session-id", Cwd: h.cfg.AgentDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(header, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	id, _, err := readSession(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := sessionlease.New(h.cfg.SessionsDir(), lease.Ident{Host: "host-a", PID: 1}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range [...]string{hostSessionKey(id), id.Path} {
		holder, err := m.Acquire(key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.terminal(t.Context(), path); err == nil || !strings.Contains(err.Error(), "ssh host-a") {
			t.Errorf("terminal error = %v, want SSH hint for host-a", err)
		}
		if err := holder.Release(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.terminal(t.Context(), path); !errors.Is(err, hostctl.ErrHostExited) {
		t.Errorf("terminal error after lease release = %v, want host exit", err)
	}
}
