package exchange_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

const processCrash = 42

func TestRemoteCrashDoesNotReplay(t *testing.T) {
	mail, anchor := openTestMailbox(t)
	req := exchange.HostRequest{ID: "input", Host: "remote", SessionPath: "/sessions/work.jsonl", SessionID: "work", Message: "apply"}
	if err := mail.SubmitHost(req); err != nil {
		t.Fatal(err)
	}
	runExchangeProcess(t, anchor, "host-crash", processCrash)
	if _, ok, err := mail.HostResult(req.ID); err != nil || ok {
		t.Fatalf("receipt exists before recovery: %v, %v", ok, err)
	}
	runExchangeProcess(t, anchor, "host-recover", 0)
	got, ok, err := mail.HostResult(req.ID)
	if err != nil || !ok || got.State != exchange.HandoffUnknown {
		t.Fatalf("recovered receipt: %+v, %v, %v", got, ok, err)
	}
	sideEffect, err := os.ReadFile(anchor + ".effect")
	if err != nil || string(sideEffect) != req.Message {
		t.Fatalf("host effect: %q, %v", sideEffect, err)
	}
	ids, err := mail.HostIDs(req.Host, "")
	if err != nil || len(ids) != 0 {
		t.Fatalf("unknown request remained queued: %v, %v", ids, err)
	}
}

func TestOwnerCrashPublishesSavedResultOnce(t *testing.T) {
	mail, anchor := openTestMailbox(t)
	req := exchange.CLIRequest{ID: "cli", Op: "send-file", Message: "effect committed"}
	if err := mail.Submit(req); err != nil {
		t.Fatal(err)
	}
	runExchangeProcess(t, anchor, "owner-crash", processCrash)
	if pending, err := mail.Pending(); err != nil || !pending {
		t.Fatalf("request lost at exit: %v, %v", pending, err)
	}
	if _, ok, err := mail.Result(req.ID); err != nil || ok {
		t.Fatalf("result exists before recovery: %v, %v", ok, err)
	}
	runExchangeProcess(t, anchor, "owner-recover", 0)
	got, ok, err := mail.Result(req.ID)
	if err != nil || !ok || len(got.Lines) != 1 || got.Lines[0] != req.Message {
		t.Fatalf("recovered result: %+v, %v, %v", got, ok, err)
	}
	if err := mail.Ack(req.ID); err != nil {
		t.Fatal(err)
	}
	runExchangeProcess(t, anchor, "owner-recover", 0)
	if _, ok, err = mail.Result(req.ID); err != nil || ok {
		t.Fatalf("repeat recovery republished result: %v, %v", ok, err)
	}
}

func openTestMailbox(t testing.TB) (*exchange.Store, string) {
	t.Helper()
	anchor := filepath.Join(t.TempDir(), "core.sqlite")
	mail, err := exchange.Open(anchor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mail.Close(); err != nil {
			t.Error(err)
		}
	})
	return mail, anchor
}

func runExchangeProcess(t *testing.T, anchor, mode string, wantExit int) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestExchangeProcess$", "--", anchor, mode)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if wantExit != 0 && errors.As(err, &exit) && exit.ExitCode() == wantExit {
		return
	}
	if wantExit == 0 && err == nil {
		return
	}
	t.Fatalf("%s: expected exit %d, got %v\n%s", mode, wantExit, err, out)
}

func TestExchangeProcess(t *testing.T) {
	args := os.Args
	if len(args) != 5 || args[2] != "--" {
		t.Skip("test subprocess entry point")
	}
	anchor, mode := args[3], args[4]
	mail, err := exchange.Open(anchor)
	if err != nil {
		t.Fatal(err)
	}
	defer mail.Close()
	ctx, at := t.Context(), time.Unix(1, 0)
	switch mode {
	case "host-crash":
		err = mail.DeliverHost(ctx, "remote", "input", at, func(_ context.Context, req exchange.HostRequest) (exchange.CLIResult, error) {
			crashAfterEffect(t, anchor+".effect", req.Message)
			return exchange.CLIResult{}, nil
		})
	case "host-recover":
		recoverRemote(t, mail, at)
	case "owner-crash", "owner-recover":
		err = mail.RunCLI(ctx, "cli", at, processOwner{t: t, anchor: anchor, mode: mode})
	default:
		t.Fatalf("unknown subprocess mode %q", mode)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func recoverRemote(t *testing.T, mail *exchange.Store, at time.Time) {
	t.Helper()
	if err := mail.DeliverHost(t.Context(), "remote", "input", at, func(context.Context, exchange.HostRequest) (exchange.CLIResult, error) {
		return exchange.CLIResult{}, errors.New("host invoked a second time")
	}); err != nil {
		t.Fatal(err)
	}
	if err := mail.RecoverHost(t.Context(), "remote", "input", at, func(context.Context, exchange.HostRequest) (exchange.CLIResult, bool, error) {
		return exchange.CLIResult{}, false, nil
	}); err != nil {
		t.Fatal(err)
	}
}

type processOwner struct {
	t            *testing.T
	anchor, mode string
}

func (p processOwner) SavedCLIResult(_ context.Context, id string) (exchange.CLIResult, bool, error) {
	b, err := os.ReadFile(p.anchor + "." + id)
	if errors.Is(err, os.ErrNotExist) {
		return exchange.CLIResult{}, false, nil
	}
	return exchange.CLIResult{Lines: []string{string(b)}}, err == nil, err
}

func (p processOwner) ExecuteCLI(_ context.Context, req exchange.CLIRequest) (exchange.CLIResult, error) {
	if p.mode != "owner-crash" {
		return exchange.CLIResult{}, errors.New("business executed a second time")
	}
	crashAfterEffect(p.t, p.anchor+"."+req.ID, req.Message)
	return exchange.CLIResult{}, nil
}

func crashAfterEffect(t *testing.T, path, message string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := f.WriteString(message)
	if err = errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		t.Fatal(err)
	}
	os.Exit(processCrash)
}
