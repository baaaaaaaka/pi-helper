package perf

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

const postRoute = "POST /chats/{chat}/messages"

func TestDeliveryOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	graph, adapter, st := deliveryFixture(t, "order", nil)
	conv := createChat(t, graph, st, "ordered", "s001", store.KindWork)
	items := []string{"order-first", "order-second", "order-third"}
	queueOrder(t, adapter, st, conv, items)

	entered := make(chan struct{})
	release := make(chan struct{})
	fault := graph.AddFault(fakegraph.Fault{
		Name: "delayed-acceptance-lost-response", Kind: fakegraph.FaultAcceptedLost,
		Route: postRoute, ChatID: "ordered", Times: 1,
		Match: func(r fakegraph.Request) bool {
			if !strings.Contains(r.Body, items[0]) {
				return false
			}
			select {
			case <-entered:
			default:
				close(entered)
			}
			select {
			case <-release:
			case <-ctx.Done():
			}
			return true
		},
	})

	timing := engine.ProductionTiming()
	runtime, stop := startSender(t, ctx, st, adapter, timing)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("the first POST did not reach the delayed-acceptance barrier")
	}
	assertLocalOrder(t, st, conv, items, store.OutSending)
	close(release)
	waitCycle(t, ctx, runtime)
	stop()
	assertAttempts(t, graph, items)

	runtime, stop = startSender(t, ctx, st, adapter, timing)
	waitCycle(t, ctx, runtime)
	stop()
	assertAttempts(t, graph, items)
	if fault.Fired() != 1 || len(graph.Messages("ordered")) != len(items) {
		t.Fatal("accepted messages were duplicated or lost")
	}
	t.Logf("B-ORD-1: %d rows committed in order, %d POST attempts across restart, one accepted with unknown response", len(items), len(items))
}

func deliveryFixture(t *testing.T, instance string, transport http.RoundTripper) (*fakegraph.Server, *teams.Adapter, *store.Store) {
	t.Helper()
	graph := fakegraph.New(fakegraph.Options{})
	t.Cleanup(graph.Close)
	access, _ := graph.IssueTokens(instance)
	seam, err := testseam.Parse((harness.Seam{ProductionTiming: true}).Value(graph.URL(), instance, 0))
	check(t, err)
	adapter, err := teams.New(teams.Config{HTTP: seam.Client(&http.Client{Transport: transport}), Tokens: token(access)})
	check(t, err)
	st, err := store.Open(filepath.Join(t.TempDir(), "core.sqlite"))
	check(t, err)
	t.Cleanup(func() { check(t, st.Close()) })
	_, err = st.Acquire(store.Ident{Host: "perf", BootID: "fixture", PID: 1})
	check(t, err)
	createChat(t, graph, st, "control", "control", store.KindControl)
	return graph, adapter, st
}

func createChat(t *testing.T, graph *fakegraph.Server, st *store.Store, chat, label, kind string) int64 {
	t.Helper()
	graph.SeedChat(chat, "Perf "+label)
	var id int64
	check(t, st.Update(func(tx *store.Tx) error {
		var err error
		id, err = tx.CreateConversation(store.NewConversation{
			Label: label, Kind: kind, Channel: "teams", ExtChatID: chat, Title: "Perf " + label, TitleSource: "user",
		})
		return err
	}))
	return id
}

func queueOrder(t *testing.T, adapter *teams.Adapter, st *store.Store, conv int64, items []string) {
	t.Helper()
	rows := make([]store.OutMsg, 0, len(items))
	for _, text := range items {
		parts, err := adapter.Render(t.Context(), channel.RichDoc{Label: "Perf", Markdown: text})
		check(t, err)
		if len(parts) != 1 {
			t.Fatalf("expected one part for %q", text)
		}
		rows = append(rows, store.OutMsg{
			DeliveryKey: text, Kind: store.OutNotice, Body: parts[0].Body, BodyHash: []byte(parts[0].Hash),
		})
	}
	check(t, st.Update(func(tx *store.Tx) error {
		n, err := tx.Enqueue(conv, rows)
		if err == nil && n != len(rows) {
			return fmt.Errorf("queued %d of %d rows", n, len(rows))
		}
		return err
	}))
	assertLocalOrder(t, st, conv, items, store.OutQueued)
}

func assertLocalOrder(t *testing.T, st *store.Store, conv int64, keys []string, headState string) {
	t.Helper()
	check(t, st.Read(func(tx *store.Tx) error {
		rows, err := tx.PendingOutbox(conv)
		if err != nil {
			return err
		}
		if len(rows) != len(keys) {
			return fmt.Errorf("pending rows: got %d want %d", len(rows), len(keys))
		}
		for i, row := range rows {
			state := store.OutQueued
			if i == 0 {
				state = headState
			}
			if row.Seq != int64(i+1) || row.DeliveryKey != keys[i] || row.State != state {
				return fmt.Errorf("row %d got (%d,%s,%s), want (%d,%s,%s)", i, row.Seq, row.DeliveryKey, row.State, i+1, keys[i], state)
			}
		}
		return nil
	}))
}

func assertAttempts(t *testing.T, graph *fakegraph.Server, keys []string) {
	t.Helper()
	attempts := graph.Requests(fakegraph.RequestFilter{Route: postRoute, ChatID: "ordered"})
	if len(attempts) != len(keys) {
		t.Fatalf("POST attempts: %v", attempts)
	}
	for i, attempt := range attempts {
		if !strings.Contains(attempt.Body, keys[i]) {
			t.Fatalf("attempt %d: %q", i, attempt.Body)
		}
	}
	if attempts[0].Status != http.StatusCreated || attempts[0].Outcome != "dropped" {
		t.Fatalf("first POST did not lose its response after acceptance: %+v", attempts[0])
	}
}

type noTurnAgent struct{ engine.Agent }

func (noTurnAgent) Prepare(context.Context) error { return nil }
func (noTurnAgent) Maintain()                     {}
func (noTurnAgent) Close()                        {}

func startSender(t *testing.T, ctx context.Context, st *store.Store, adapter channel.Channel, timing engine.Timing) (*engine.Engine, func()) {
	t.Helper()
	return startSenderConfig(t, ctx, engine.Config{Store: st, Channel: adapter, Agent: noTurnAgent{}, Timing: timing})
}

func startSenderConfig(t *testing.T, ctx context.Context, cfg engine.Config) (*engine.Engine, func()) {
	t.Helper()
	e, err := engine.New(cfg)
	check(t, err)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	stop := sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("engine shutdown: %v", err)
		}
	})
	t.Cleanup(stop)
	return e, stop
}

func waitCycle(t *testing.T, ctx context.Context, e *engine.Engine) {
	t.Helper()
	tick := time.NewTicker(engine.ProductionTiming().Tick)
	defer tick.Stop()
	for {
		if e.CycleDone() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("engine did not complete its read and send cycle")
		case <-tick.C:
		}
	}
}
