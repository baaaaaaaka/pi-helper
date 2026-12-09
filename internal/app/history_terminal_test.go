package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/local/hostctl"
)

func TestHistoryNewStartsManagedTerminalInSelectedProject(t *testing.T) {
	root := t.TempDir()
	project := t.TempDir()
	now := func() time.Time { return time.Unix(100, 0) }
	h := hostPool{cfg: Config{AgentDir: root, RuntimeDir: root, Now: now}, self: lease.Ident{Host: "test", PID: 1}}
	started := errors.New("matched new session reservation")
	ctl, err := hostctl.New(hostctl.Config{MaxHosts: 1, PeakRSS: 1, MemoryBudget: 1, Now: now, ReportCrash: func(hostctl.Crash) {},
		Start: func(_ context.Context, req hostctl.Reservation) (hostctl.Host, error) {
			if req.Cwd != project || req.Session.HeaderID != "" || req.Session.Path == "" {
				t.Fatalf("bad new session reservation: %+v", req)
			}
			return nil, started
		}})
	if err != nil {
		t.Fatal(err)
	}
	h.ctl = ctl
	if _, err := h.terminal(t.Context(), historyNewPrefix+project); !errors.Is(err, started) {
		t.Fatalf("new entry did not start a managed host: %v", err)
	}
}

func TestHistoryForkStartsIndependentManagedTerminal(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent.jsonl")
	cwd, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	record := `{"type":"session","version":3,"id":"parent","cwd":` + string(cwd) + "}\n" +
		`{"type":"message","id":"one","parentId":null,"message":{"role":"assistant","stopReason":"stop","content":"answer"}}` + "\n"
	if err := os.WriteFile(parent, []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	id, _, err := readSession(parent)
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Unix(100, 0) }
	h := hostPool{cfg: Config{AgentDir: root, RuntimeDir: root, Now: now}, self: lease.Ident{Host: "test", PID: 1}}
	started := errors.New("matched fork reservation")
	h.ctl, err = hostctl.New(hostctl.Config{MaxHosts: 1, PeakRSS: 1, MemoryBudget: 1, Now: now, ReportCrash: func(hostctl.Crash) {},
		Start: func(_ context.Context, req hostctl.Reservation) (hostctl.Host, error) {
			if req.Session.Path == id.Path || req.Session.HeaderID == id.HeaderID || req.Cwd != root {
				t.Fatalf("bad fork reservation: %+v", req)
			}
			forkParent, err := json.Marshal(id.Path)
			if err != nil {
				return nil, err
			}
			child, err := os.ReadFile(req.Session.Path)
			if err != nil || !bytes.Contains(child, []byte(`"parentSession":`+string(forkParent))) {
				t.Fatalf("missing fork snapshot: %s, %v", child, err)
			}
			return nil, started
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.terminal(t.Context(), "history-fork:"+piagent.ThreadID(id)); !errors.Is(err, started) {
		t.Fatalf("fork entry did not start a managed host: %v", err)
	}
}
