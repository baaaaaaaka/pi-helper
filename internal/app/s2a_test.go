package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

func TestS2ADisabledScopeLeavesRemoteInputPending(t *testing.T) {
	dir := t.TempDir()
	anchor := filepath.Join(dir, "core.sqlite")
	mail, err := exchange.Open(anchor)
	testOK(t, err)
	defer mail.Close()
	req := exchange.HostRequest{ID: "turn", Host: "peer", SessionPath: "missing.jsonl", SessionID: "work"}
	testOK(t, mail.SubmitHost(req))
	testOK(t, os.WriteFile(filepath.Join(dir, lease.DisabledFile), nil, 0600))
	rt := teamsRuntime{cfg: &TeamsConfig{Anchor: anchor}, mail: mail,
		self: lease.Ident{Host: "peer"}, now: func() time.Time { return time.Unix(123, 0) },
		hosts: &hostPool{cfg: Config{AgentDir: t.TempDir()}}}
	testOK(t, rt.hostInbox().handle(t.Context(), req.ID))
	ids, err := mail.HostIDs(req.Host, "")
	if err != nil || len(ids) != 1 || ids[0] != req.ID {
		t.Fatalf("disabled mailbox lost the pending request: %v, %v", ids, err)
	}
}

func TestS2AMailboxExpirySchedulesBacklogForNextTick(t *testing.T) {
	mail, err := exchange.Open(filepath.Join(t.TempDir(), "core.sqlite"))
	testOK(t, err)
	defer mail.Close()
	const receipts = 200
	now := time.Unix(200_000, 0)
	for i := range receipts {
		req := exchange.HostRequest{ID: fmt.Sprintf("receipt-%d", i), Host: "peer", SessionPath: "work.jsonl", SessionID: "work"}
		testOK(t, mail.SubmitHost(req))
		testOK(t, mail.DeliverHost(t.Context(), req.Host, req.ID, now.Add(-48*time.Hour), func(context.Context, exchange.HostRequest) (exchange.CLIResult, error) {
			return exchange.CLIResult{}, nil
		}))
	}
	runtime := teamsRuntime{}
	next := runtime.expireMailbox(mail, now)
	runtime.expireMailbox(mail, next)
	if next.Sub(now) > mailboxInterval {
		t.Errorf("next expiry is scheduled after %s", next.Sub(now))
	}
	remaining, err := mail.Expire(now.Add(-mailboxRetention))
	testOK(t, err)
	if len(remaining) != 0 {
		t.Fatalf("%d expired receipts remain after two ticks", len(remaining))
	}
}

func TestS2ATeamsServiceRetriesTransientOwnerLookup(t *testing.T) {
	anchor := filepath.Join(t.TempDir(), "core.sqlite")
	now := func() time.Time { return time.Unix(900, 0) }
	r := teamsRuntime{cfg: &TeamsConfig{Anchor: anchor}, self: lease.Ident{Host: "local", Boot: "boot", PID: 1},
		now: now, log: &diagnostics{out: io.Discard, now: now}, observe: func(Mode, int64) {}}
	var attempts, waits int
	stop := errors.New("fixture completed")
	serve := func(context.Context, *lease.Holder) error {
		attempts++
		if attempts == 1 {
			return ownerLookupError(&channel.Rejected{Err: errors.New("temporary Graph failure")})
		}
		return stop
	}
	wait := func(context.Context, time.Duration) error {
		waits++
		info, err := lease.Read(anchor)
		testOK(t, err)
		if info.Head.State != lease.Released && info.HeadGen != 0 {
			t.Fatalf("lease was not released before the retry: %+v", info)
		}
		return nil
	}
	if err := r.runOwnerWith(t.Context(), serve, wait); !errors.Is(err, stop) || attempts != 2 || waits != 1 {
		t.Fatalf("attempts=%d waits=%d err=%v", attempts, waits, err)
	}
}

func TestS2AHostAdmissionReceiptRetriesOnNextMailboxTick(t *testing.T) {
	anchor := filepath.Join(t.TempDir(), "core.sqlite")
	mail, err := exchange.Open(anchor)
	testOK(t, err)
	defer mail.Close()
	db, err := sql.Open("sqlite", exchange.Path(anchor))
	testOK(t, err)
	defer db.Close()
	now := func() time.Time { return time.Unix(900, 0) }
	req := exchange.HostRequest{ID: "turn", Host: "peer", SessionPath: "work.jsonl", SessionID: "work"}
	testOK(t, mail.SubmitHost(req))
	testOK(t, mail.DeliverHost(t.Context(), req.Host, req.ID, now(), func(context.Context, exchange.HostRequest) (exchange.CLIResult, error) {
		return exchange.CLIResult{}, nil
	}))
	m := hostInbox{mail: mail, handoffs: newHostHandoffs(), log: &diagnostics{out: io.Discard, now: now}}
	if !m.handoffs.take() {
		t.Fatal("fixture could not reserve an admission slot")
	}
	_, err = db.Exec("ALTER TABLE results RENAME TO inaccessible")
	testOK(t, err)
	m.recordAdmission(hostDisposition{id: req.ID, status: exchange.HostFailed})
	_, err = db.Exec("ALTER TABLE inaccessible RENAME TO results")
	testOK(t, err)
	m.retryAdmissions()
	receipt, found, err := mail.HostResult(req.ID)
	if err != nil || !found || receipt.Disposition != exchange.HostFailed || len(m.handoffs.slots) != 0 {
		t.Fatalf("receipt=%+v found=%v slots=%d err=%v", receipt, found, len(m.handoffs.slots), err)
	}
}
