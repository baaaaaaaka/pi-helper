package exchange_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

const testPageSize = 128

func TestCLIMailboxPagesAndExpiresInBatches(t *testing.T) {
	mail, _ := openTestMailbox(t)
	want := make([]string, testPageSize+1)
	for i := range want {
		want[i] = fmt.Sprintf("cli-%03d", i)
		if err := mail.Submit(exchange.CLIRequest{ID: want[i]}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := mail.IDs("")
	if err != nil || !slices.Equal(first, want[:testPageSize]) {
		t.Fatalf("first page: %v, %v", first, err)
	}
	tail, err := mail.IDs(first[len(first)-1])
	if err != nil || !slices.Equal(tail, want[testPageSize:]) {
		t.Fatalf("last page: %v, %v", tail, err)
	}
	at := time.Unix(1, 0)
	for _, id := range want {
		if err := mail.Complete(id, exchange.CLIResult{Lines: []string{}}, at); err != nil {
			t.Fatal(err)
		}
	}
	got, ok, err := mail.Result(want[0])
	if err != nil || !ok || got.Lines == nil || len(got.Lines) != 0 {
		t.Fatalf("empty lines changed: %+v, %v, %v", got, ok, err)
	}
	if err := mail.Submit(exchange.CLIRequest{ID: want[0]}); err == nil {
		t.Fatal("ID admitted while result is retained")
	}
	checkExpiry(t, mail, at, nil)
	checkExpiry(t, mail, at.Add(time.Millisecond), want[:testPageSize])
	checkExpiry(t, mail, at.Add(time.Millisecond), want[testPageSize:])
	checkExpiry(t, mail, at.Add(time.Millisecond), nil)
}

func checkExpiry(t *testing.T, mail *exchange.Store, before time.Time, want []string) {
	t.Helper()
	got, err := mail.Expire(before)
	slices.Sort(got)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("expire before %v: got %v, want %v, error %v", before, got, want, err)
	}
}

func TestHostRoutingAndClaim(t *testing.T) {
	mail, anchor := openTestMailbox(t)
	peer, err := exchange.Open(anchor)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	req := exchange.HostRequest{ID: "input", Host: "target", SessionPath: "/sessions/work.jsonl", SessionID: "work", Message: "apply"}
	if err := mail.SubmitHost(req); err != nil {
		t.Fatal(err)
	}
	if err := mail.Submit(exchange.CLIRequest{ID: "local"}); err != nil {
		t.Fatal(err)
	}
	ids, err := peer.IDs("")
	if err != nil || !slices.Equal(ids, []string{"local"}) {
		t.Fatalf("CLI IDs: %v, %v", ids, err)
	}
	ids, err = peer.HostIDs(req.Host, "")
	if err != nil || !slices.Equal(ids, []string{req.ID}) {
		t.Fatalf("host IDs: %v, %v", ids, err)
	}
	at := time.Unix(1, 0)
	if err := peer.DeliverHost(t.Context(), "other", req.ID, at, unexpectedHostCall); err != nil {
		t.Fatal(err)
	}
	if err := mail.DeliverHost(t.Context(), req.Host, req.ID, at, func(ctx context.Context, got exchange.HostRequest) (exchange.CLIResult, error) {
		if got != req {
			t.Fatalf("delivery target: %+v", got)
		}
		err := peer.DeliverHost(ctx, req.Host, req.ID, at, unexpectedHostCall)
		return exchange.CLIResult{Lines: []string{"entry"}}, err
	}); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, peer, req.ID, "entry")
	if _, ok, err := peer.Result(req.ID); err != nil || ok {
		t.Fatalf("host receipt returned as CLI result: %v, %v", ok, err)
	}
	if err := mail.SubmitHost(req); err == nil {
		t.Fatal("host request admitted twice")
	}
}

func unexpectedHostCall(context.Context, exchange.HostRequest) (exchange.CLIResult, error) {
	return exchange.CLIResult{}, errors.New("unexpected call to host")
}

func TestRecoverHostWithEvidence(t *testing.T) {
	mail, _ := openTestMailbox(t)
	req := exchange.HostRequest{ID: "input", Host: "remote", SessionPath: "/sessions/work.jsonl", SessionID: "work"}
	if err := mail.SubmitHost(req); err != nil {
		t.Fatal(err)
	}
	ctx, at := t.Context(), time.Unix(1, 0)
	lostReply := errors.New("lost reply")
	if err := mail.DeliverHost(ctx, req.Host, req.ID, at, func(context.Context, exchange.HostRequest) (exchange.CLIResult, error) {
		return exchange.CLIResult{}, lostReply
	}); !errors.Is(err, lostReply) {
		t.Fatalf("delivery error: %v", err)
	}
	lookupError := errors.New("evidence read failed")
	if err := mail.RecoverHost(ctx, req.Host, req.ID, at, func(context.Context, exchange.HostRequest) (exchange.CLIResult, bool, error) {
		return exchange.CLIResult{}, false, lookupError
	}); !errors.Is(err, lookupError) {
		t.Fatalf("recovery error: %v", err)
	}
	if _, ok, err := mail.HostResult(req.ID); err != nil || ok {
		t.Fatalf("receipt published after lookup error: %v, %v", ok, err)
	}
	if err := mail.RecoverHost(ctx, req.Host, req.ID, at, func(_ context.Context, got exchange.HostRequest) (exchange.CLIResult, bool, error) {
		if got != req {
			t.Fatalf("lookup target: %+v", got)
		}
		return exchange.CLIResult{Lines: []string{"input mapping"}}, true, nil
	}); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, mail, req.ID, "input mapping")
}

func checkReceipt(t *testing.T, mail *exchange.Store, id, line string) {
	t.Helper()
	got, ok, err := mail.HostResult(id)
	if err != nil || !ok || got.State != exchange.HandoffAcknowledged || !slices.Equal(got.Lines, []string{line}) {
		t.Fatalf("receipt: %+v, %v, %v", got, ok, err)
	}
}

func TestOpenExistingMailbox(t *testing.T) {
	mail, anchor := openTestMailbox(t)
	if err := mail.Submit(exchange.CLIRequest{ID: "retained"}); err != nil {
		t.Fatal(err)
	}
	if err := mail.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := exchange.OpenReadOnly(anchor)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := reader.Request("retained"); err != nil || !ok {
		t.Fatalf("read-only request: %v, %v", ok, err)
	}
	if err := reader.Submit(exchange.CLIRequest{ID: "illegal"}); err == nil {
		t.Fatal("read-only handle wrote a request")
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(exchange.Path(anchor)); err != nil {
		t.Fatal(err)
	}
	if replacement, err := exchange.Open(anchor); err == nil {
		replacement.Close()
		t.Fatal("recreated a missing published mailbox")
	}
}
