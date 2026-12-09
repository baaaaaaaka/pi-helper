package piagent

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

const s2aHeader = `{"type":"session","version":3,"id":"work","cwd":"/work"}` + "\n"
const s2aFinished = s2aHeader + `{"type":"message","id":"user","parentId":null,"message":{"role":"user","content":"request"}}
{"type":"custom","customType":"pih.input","id":"mapped","parentId":"user","data":{"inputId":"input","entryId":"user","source":"teams"}}
{"type":"message","id":"final","parentId":"mapped","message":{"role":"assistant","content":"done","stopReason":"stop"}}
{"type":"custom","customType":"pih.run","id":"settled","parentId":"final","data":{"runId":"input","entryId":"final","outcome":"completed"}}
`

func s2aRemote(t *testing.T) (*Adapter, *attempt) {
	t.Helper()
	id := target{Path: filepath.Join(t.TempDir(), "work.jsonl"), ID: "work"}
	anchor := filepath.Join(t.TempDir(), "core.sqlite")
	mail, err := exchange.Open(anchor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mail.Close() })
	remote := &Remote{Mailbox: mail, Fence: func() error { return nil },
		RequestID: func() string { return "fixed" },
		Route:     func(session.SessionID) (string, string, error) { return "peer", "work.jsonl", nil },
		FilesDir:  filepath.Dir(anchor)}
	a := New(Config{Remote: remote})
	t.Cleanup(a.models.close)
	r := newAttempt(id, "input", Endpoint{})
	t.Cleanup(r.stopWait)
	r.remote = &remoteTurn{config: remote, request: exchange.HostRequest{
		ID: r.key, Host: "peer", SessionPath: "work.jsonl", SessionID: "work",
	}}
	return a, r
}

func s2aHostReceipt(t *testing.T, r *attempt, req exchange.HostRequest) {
	t.Helper()
	mail := r.remote.config.Mailbox
	if err := mail.SubmitHost(req); err != nil {
		t.Fatal(err)
	}
	err := mail.DeliverHost(t.Context(), req.Host, req.ID, time.Unix(1, 0), func(context.Context, exchange.HostRequest) (exchange.CLIResult, error) {
		return exchange.CLIResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestS2ARemoteReadFailuresKeepFollowingAcceptedInput(t *testing.T) {
	t.Run("transcript read", func(t *testing.T) { s2aReadRetry(t, makeTranscriptVisible) })
	t.Run("receipt read", func(t *testing.T) { s2aReadRetry(t, makeReceiptVisible) })
}

func s2aReadRetry(t *testing.T, recover func(*testing.T, *attempt) func()) {
	t.Helper()
	a, r := s2aRemote(t)
	s2aHostReceipt(t, r, r.remote.request)
	fix := recover(t, r)
	ticks := make(chan time.Time, 1)
	count := 0
	r.remote.config.ObserveFailure = func() {
		count++
		if count != 1 {
			t.Fatal("observation did not recover after one failure")
		}
		fix()
		ticks <- time.Time{}
	}
	out, err := a.followRemoteRun(t.Context(), r, engine.TurnHooks{}, ticks)
	if count != 1 || err != nil || out.Status != engine.StatusCompleted || out.Final != "done" {
		t.Fatalf("observations=%d outcome=%+v err=%v", count, out, err)
	}
}

func makeTranscriptVisible(t *testing.T, r *attempt) func() {
	return func() {
		if err := os.WriteFile(r.target.Path, []byte(s2aFinished), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func makeReceiptVisible(t *testing.T, r *attempt) func() {
	makeTranscriptVisible(t, r)()
	db, err := sql.Open("sqlite", exchange.Path(filepath.Join(r.remote.config.FilesDir, "core.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("ALTER TABLE results RENAME TO inaccessible"); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := db.Exec("ALTER TABLE inaccessible RENAME TO results"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestS2ARemoteAdmissionFailureSettlesWithoutInputMapping(t *testing.T) {
	a, r := s2aRemote(t)
	if err := os.WriteFile(r.target.Path, []byte(s2aHeader), 0600); err != nil {
		t.Fatal(err)
	}
	s2aHostReceipt(t, r, r.remote.request)
	observer := RemoteAdmission{key: r.key, target: r.target}
	observer.note(event{Type: "input", InputID: r.key, Source: "teams", Status: "failed"})
	if err := r.remote.config.Mailbox.RecordHostDisposition(r.key, observer.disposition); err != nil {
		t.Fatal(err)
	}
	var previous os.FileInfo
	out, done, err := a.inspectRemoteRun(t.Context(), r, engine.TurnHooks{}, &previous)
	if err != nil || !done || !out.NotStarted {
		t.Fatalf("failed input remained active: done=%v outcome=%+v err=%v", done, out, err)
	}
}

func TestS2ARemoteSteerUsesReceiptForPinnedRun(t *testing.T) {
	a, r := s2aRemote(t)
	thread := ThreadID(r.target.session())
	r.thread = thread
	if err := a.register(1, r); err != nil {
		t.Fatal(err)
	}
	req := r.remote.request
	req.ID, req.Operation, req.TargetInput = remoteSteerKey("supplement"), exchange.HostSteer, "active"
	s2aHostReceipt(t, r, req)
	if err := r.remote.config.Mailbox.RecordHostDisposition(req.ID, exchange.HostDelivered); err != nil {
		t.Fatal(err)
	}
	turn := engine.TurnRequest{ConvID: 1, ThreadID: thread, TurnKey: "supplement"}
	if err := a.Steer(t.Context(), turn, "active"); err != nil {
		t.Fatal(err)
	}
	turn.TurnKey = "later"
	req.ID = remoteSteerKey(turn.TurnKey)
	s2aHostReceipt(t, r, req)
	if err := r.remote.config.Mailbox.RecordHostDisposition(req.ID, exchange.HostSteerExpired); err != nil {
		t.Fatal(err)
	}
	if err := a.Steer(t.Context(), turn, "active"); !errors.Is(err, engine.ErrSteerExpired) {
		t.Fatalf("expired steer completed unexpectedly: %v", err)
	}
}

func TestS2ARemoteSettingsWaitForHostReceipt(t *testing.T) {
	a, r := s2aRemote(t)
	req := r.remote.request
	req.ID, req.Operation = "settings:fixed", exchange.HostSettings
	req.Model, req.Effort = "provider/model", "low"
	s2aHostReceipt(t, r, req)
	thread := ThreadID(r.target.session())
	ok, err := a.ApplyLiveSettings(t.Context(), thread, req.Model, req.Effort)
	if !ok || err != nil {
		t.Fatalf("remote live settings applied=%t err=%v", ok, err)
	}
}

func TestS2ARemoteRunSelectsTranscriptProgress(t *testing.T) {
	a, r := s2aRemote(t)
	if !a.TranscriptProgressFor(ThreadID(r.target.session())) || a.TranscriptProgressFor("") {
		t.Fatal("remote progress did not select the existing transcript publisher")
	}
}
