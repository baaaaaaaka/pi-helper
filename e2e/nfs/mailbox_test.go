//go:build linux

package nfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	requestID = "request"
	effect    = "executed"
	crashCode = 42
)

func openExchange(t *testing.T, path string) *exchange.Store {
	t.Helper()
	mail, err := exchange.Open(path)
	check(t, err)
	t.Cleanup(func() { check(t, mail.Close()) })
	return mail
}

// This uses the same crash boundary as exchange/recovery_test.go, with the
// durable result in the business WAL and execution on separate NFS clients.
func TestCLIMailbox(t *testing.T) {
	root, role := scenario(t)
	anchor := filepath.Join(root, "core.sqlite")
	mail := openExchange(t, anchor)
	switch role {
	case "submit":
		check(t, mail.Submit(exchange.CLIRequest{ID: requestID, Op: "send-file", Message: effect}))
	case "crash", "recover":
		runCLI(t, anchor, mail, role)
	case "verify":
		wantResult(t, mail)
		check(t, mail.Ack(requestID))
	case "drained":
		if _, ok, err := mail.Result(requestID); err != nil || ok {
			t.Fatalf("result published again: %v, %v", ok, err)
		}
		pending, err := mail.Pending()
		check(t, err)
		if pending {
			t.Fatal("request still queued")
		}
	default:
		t.Fatalf("unknown role %q", role)
	}
}

func runCLI(t *testing.T, anchor string, mail *exchange.Store, role string) {
	t.Helper()
	if role == "recover" {
		pending, err := mail.Pending()
		check(t, err)
		_, found, err := mail.Result(requestID)
		check(t, err)
		if !pending || found {
			t.Fatalf("before takeover: pending = %v, receipt = %v", pending, found)
		}
	}
	h := takeLease(t, anchor)
	plan := h.Plan()
	if role == "recover" {
		if plan.InPlace || plan.FromGen == 0 || plan.Src == plan.DB {
			t.Fatalf("want a new generation after cross-host crash: %+v", plan)
		}
		check(t, store.CopySnapshot(plan.Src, plan.DB))
	}
	db, err := store.OpenWith(plan.DB, store.Options{Lease: h})
	check(t, err)
	t.Cleanup(func() { check(t, db.Close()) })
	check(t, h.Activate())
	self := identity(t)
	_, err = db.Acquire(store.Ident{Host: self.Host, PID: self.PID, BootID: self.Boot})
	check(t, err)
	owner := cliOwner{db: db, role: role}
	check(t, mail.RunCLI(t.Context(), requestID, time.Unix(1, 0), owner))
	wantResult(t, mail)
}

type cliOwner struct {
	db   *store.Store
	role string
}

func (o cliOwner) SavedCLIResult(_ context.Context, id string) (out exchange.CLIResult, ok bool, err error) {
	err = o.db.Read(func(tx *store.Tx) error {
		p, _, err := tx.CLIProgress(id)
		if p.Result != nil {
			out, ok = exchange.CLIResult(*p.Result), true
		}
		return err
	})
	return
}

func (o cliOwner) ExecuteCLI(_ context.Context, req exchange.CLIRequest) (exchange.CLIResult, error) {
	if o.role != "crash" {
		return exchange.CLIResult{}, errors.New("CLI business action would run again")
	}
	err := o.db.Update(func(tx *store.Tx) error {
		return tx.SetCLIProgress(req.ID, store.CLIProgress{Result: &store.CLIResult{Lines: []string{req.Message}}})
	})
	if err == nil {
		fmt.Println("CLI result committed before mailbox publication")
		os.Exit(crashCode)
	}
	return exchange.CLIResult{}, err
}

func wantResult(t *testing.T, mail *exchange.Store) {
	t.Helper()
	got, ok, err := mail.Result(requestID)
	if err != nil || !ok || got.Error != "" || !slices.Equal(got.Lines, []string{effect}) {
		t.Fatalf("mailbox result = %+v, %v, %v", got, ok, err)
	}
}

func TestHostInbox(t *testing.T) {
	root, role := scenario(t)
	mail := openExchange(t, filepath.Join(root, "core.sqlite"))
	req := exchange.HostRequest{
		ID: requestID, Host: "host-b", SessionPath: filepath.Join(root, "session.jsonl"),
		SessionID: "session", Message: effect,
	}
	at := time.Unix(1, 0)
	switch role {
	case "submit":
		check(t, mail.SubmitHost(req))
	case "crash":
		check(t, mail.DeliverHost(t.Context(), identity(t).Host, req.ID, at, func(_ context.Context, got exchange.HostRequest) (exchange.CLIResult, error) {
			if got != req {
				return exchange.CLIResult{}, fmt.Errorf("host request = %+v, want %+v", got, req)
			}
			recordEffect(t, got.SessionPath, got.Message)
			fmt.Println("host effect synced before inbox receipt")
			os.Exit(crashCode)
			return exchange.CLIResult{}, nil
		}))
	case "unacknowledged":
		if _, found, err := mail.HostResult(req.ID); err != nil || found {
			t.Fatalf("receipt exists before recovery: %v, %v", found, err)
		}
		verifyEffect(t, req)
	case "recover":
		recoverInbox(t, mail, req, at)
	case "verify":
		got, found, err := mail.HostResult(req.ID)
		if err != nil || !found || got.State != exchange.HandoffUnknown {
			t.Fatalf("receipt = %+v, %v, %v", got, found, err)
		}
		ids, err := mail.HostIDs(req.Host, "")
		check(t, err)
		if len(ids) != 0 {
			t.Fatalf("interrupted request still queued: %v", ids)
		}
		verifyEffect(t, req)
	default:
		t.Fatalf("unknown role %q", role)
	}
}

func recoverInbox(t *testing.T, mail *exchange.Store, req exchange.HostRequest, at time.Time) {
	t.Helper()
	host := identity(t).Host
	check(t, mail.DeliverHost(t.Context(), host, req.ID, at, func(context.Context, exchange.HostRequest) (exchange.CLIResult, error) {
		return exchange.CLIResult{}, errors.New("host delivery would run again")
	}))
	check(t, mail.RecoverHost(t.Context(), host, req.ID, at, func(_ context.Context, got exchange.HostRequest) (exchange.CLIResult, bool, error) {
		if got != req {
			return exchange.CLIResult{}, false, fmt.Errorf("recovered host request = %+v, want %+v", got, req)
		}
		// The extension can perform an effect before the host records pih.input.
		return exchange.CLIResult{}, false, nil
	}))
}

func verifyEffect(t *testing.T, req exchange.HostRequest) {
	t.Helper()
	got, err := os.ReadFile(req.SessionPath)
	check(t, err)
	if string(got) != req.Message {
		t.Fatalf("host effect = %q, want %q", got, req.Message)
	}
}
