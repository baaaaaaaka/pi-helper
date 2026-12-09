package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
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
		Start: func(context.Context, hostctl.Reservation) (hostctl.Host, error) {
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
	for _, key := range [...]string{hostSessionKey(h.cfg.SessionsDir(), id), id.Path} {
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

func TestAcquirePinsHostAndPassesReservation(t *testing.T) {
	clock := time.Unix(100, 0)
	now := func() time.Time { return clock }
	id := session.SessionID{Path: "/fixture/session.jsonl", HeaderID: "session-id"}
	pool := &hostPool{turns: make(map[int64]*managedHost)}
	socket := filepath.Join(t.TempDir(), "socket")
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	host := &managedHost{pool: pool, id: id, done: make(chan struct{}), endpoint: piagent.Endpoint{Socket: socket}}
	crashes := make(chan hostctl.Crash, 1)
	ctl, err := hostctl.New(hostctl.Config{
		MaxHosts: 1, MemoryBudget: 1, PeakRSS: 1, Now: now,
		Start: func(_ context.Context, req hostctl.Reservation) (hostctl.Host, error) {
			if req != (hostctl.Reservation{Session: id, Cwd: "/fixture", ConversationID: 7}) {
				return nil, fmt.Errorf("start reservation = %+v", req)
			}
			return host, nil
		},
		ReportCrash: func(crash hostctl.Crash) { crashes <- crash },
	})
	if err != nil {
		t.Fatal(err)
	}
	req := hostctl.Reservation{Session: id, Cwd: "/fixture", ConversationID: 7}
	lease, err := ctl.Acquire(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(host.done); <-crashes })
	defer lease.Release()
	if lease.Endpoint().Path != host.endpoint.Socket || pool.turns[7] != host || host.pins != 1 {
		t.Fatalf("lease = %+v, pins = %d, turn host = %v", lease.Endpoint(), host.pins, pool.turns[7])
	}
	clock = clock.Add(hostctl.IdleTimeout)
	if n, err := ctl.Reap(t.Context()); n != 0 || err != nil {
		t.Fatalf("reap pinned host = %d, %v", n, err)
	}
	req.Session.HeaderID = "different-id"
	if other, err := ctl.Acquire(t.Context(), req); other != nil || err == nil {
		t.Fatalf("wrong-session acquire = %v, %v", other, err)
	}
	lease.Release()
	if host.pins != 0 || pool.turns[7] != nil {
		t.Fatalf("pins = %d, turn host = %v after release", host.pins, pool.turns[7])
	}
}

func TestForkReplayReusesPublishedChild(t *testing.T) {
	dir := t.TempDir()
	h := hostPool{
		cfg:  Config{AgentDir: dir, Now: func() time.Time { return time.Unix(100, 0) }},
		self: lease.Ident{Host: "local", PID: 1},
	}
	snapshot := piagent.ForkSnapshot{Parent: session.SessionID{Path: filepath.Join(dir, "parent.jsonl"), HeaderID: "parent"}, Cwd: dir}
	fork := func() (session.SessionID, error) {
		return h.ForkForCommand(t.Context(), snapshot, "scope:command:4")
	}
	first, err := fork()
	if err != nil {
		t.Fatal(err)
	}
	next, err := fork()
	if err != nil {
		t.Fatal(err)
	}
	if next != first {
		t.Fatalf("replayed command forked %v after publishing %v", next, first)
	}
}

func TestHostPoolSelectsCurrentPiForEachLaunch(t *testing.T) {
	entry := "/pi/1/index.js"
	pool := hostPool{cfg: Config{OpenPi: func(context.Context) (PiRuntime, error) {
		return PiRuntime{Node: "/node", Entry: entry}, nil
	}}}
	first, err := pool.pi(t.Context())
	testOK(t, err)
	entry = "/pi/2/index.js"
	second, err := pool.pi(t.Context())
	testOK(t, err)
	if first.Entry != "/pi/1/index.js" || second.Entry != entry {
		t.Fatalf("first entry %q, next entry %q", first.Entry, second.Entry)
	}
}
