package perf

import (
	"bufio"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

const (
	graphInputs       = 10_000
	graphChats        = 100
	graphFaultEvery   = 500
	graphRetrySeconds = 10
)

type graphInput struct {
	ID, ChatID, Body string
	Parts            []string
	Card, Mention    json.RawMessage
}

type graphFault struct {
	Attempt, Status, RetryAfterSeconds int
	AtMillis                           int64
	Scope                              string
}

type graphPlan struct {
	AccountReadsPerSecond, AccountWritesPerSecond, ChatWritesPerSecond int
	WriteRequests, WriteAttempts                                       int
	TheoreticalMillis, DrainBudgetMillis                               int64
	Faults                                                             []graphFault
}

func TestGraphFixture(t *testing.T) {
	longTest(t)
	root := generate(t, buildBench(t), "L-GRAPH")
	plan := loadGraphPlan(t, root)
	chats := make(map[string]int)
	writes := 0
	readGraphInputs(t, root, graphInputs, func(item graphInput) {
		if len(item.Body) < 1000 || len(item.Body) > 60000 || strings.Join(item.Parts, "") != item.Body ||
			(len(item.Card) == 0) == (len(item.Mention) == 0) {
			t.Fatalf("invalid L-GRAPH input %s", item.ID)
		}
		chats[item.ChatID]++
		writes += len(item.Parts) + 1
	})
	if len(chats) != graphChats || writes != plan.WriteRequests || len(plan.Faults) != plan.WriteAttempts/graphFaultEvery {
		t.Fatalf("fixture counts: chats=%d writes=%d plan=%+v", len(chats), writes, plan)
	}
	for i, fault := range plan.Faults {
		scope := [...]string{"chat", "account", "call"}[i%3]
		if fault.Attempt != (i+1)*graphFaultEvery || fault.Scope != scope ||
			fault.Status != http.StatusTooManyRequests || fault.RetryAfterSeconds != graphRetrySeconds {
			t.Errorf("invalid fault %d: %+v", i, fault)
		}
	}
	t.Logf("L-GRAPH reference: %d logical inputs in %d chats, %d accepted writes, %d attempts, theoretical %s, budget %s",
		graphInputs, len(chats), writes, plan.WriteAttempts, time.Duration(plan.TheoreticalMillis)*time.Millisecond,
		time.Duration(plan.DrainBudgetMillis)*time.Millisecond)
}

func loadGraphPlan(t *testing.T, root string) graphPlan {
	t.Helper()
	var plan graphPlan
	raw, err := os.ReadFile(filepath.Join(root, "schedule.json"))
	check(t, err)
	check(t, json.Unmarshal(raw, &plan))
	if plan.AccountReadsPerSecond != 8 || plan.AccountWritesPerSecond != 4 || plan.ChatWritesPerSecond != 1 ||
		plan.TheoreticalMillis <= 0 || plan.DrainBudgetMillis != plan.TheoreticalMillis*6/5 {
		t.Fatalf("L-GRAPH quota or threshold changed: %+v", plan)
	}
	return plan
}

func readGraphInputs(t *testing.T, root string, count int, use func(graphInput)) {
	t.Helper()
	f, err := os.Open(filepath.Join(root, "backlog.jsonl"))
	check(t, err)
	defer func() { check(t, f.Close()) }()
	dec := json.NewDecoder(bufio.NewReader(f))
	for range count {
		var item graphInput
		check(t, dec.Decode(&item))
		use(item)
	}
	if count == graphInputs && dec.More() {
		t.Fatal("L-GRAPH has extra inputs")
	}
}

func TestGraphDrain(t *testing.T) {
	longTest(t)
	if os.Getenv("PIH_PERF_GRAPH_DRAIN") == "" {
		t.Skip("set PIH_PERF_GRAPH_DRAIN=smoke, full or scaled")
	}
	root := generate(t, buildBench(t), "L-GRAPH")
	plan := loadGraphPlan(t, root)
	count, budget, scale := graphInputs, time.Duration(plan.DrainBudgetMillis)*time.Millisecond, 1
	switch os.Getenv("PIH_PERF_GRAPH_DRAIN") {
	case "smoke":
		count, budget = 5, 30*time.Second
	case "full":
	case "scaled":
		seam, err := testseam.Load(os.LookupEnv)
		check(t, err)
		if seam == nil || seam.FastInterval() != 100*time.Millisecond {
			t.Fatal("scaled drain requires PIH_TEST_ONLY_SEAM with timing=fast:100ms")
		}
		scale = int(time.Second / seam.FastInterval())
	default:
		t.Fatal("PIH_PERF_GRAPH_DRAIN must be smoke, full or scaled")
	}
	limiter := newGraphLimiter(plan, scale)
	graph, adapter, st := deliveryFixture(t, "drain", limiter)
	convs := make(map[string]int64)
	expected := 0
	readGraphInputs(t, root, count, func(item graphInput) {
		if _, ok := convs[item.ChatID]; !ok {
			convs[item.ChatID] = createChat(t, graph, st, item.ChatID, item.ChatID, store.KindWork)
		}
		expected += queueGraphInput(t, graph, st, convs[item.ChatID], item)
	})
	if count == graphInputs && expected != plan.WriteRequests {
		t.Fatalf("queued %d writes, want %d", expected, plan.WriteRequests)
	}
	elapsed := drainGraph(t, st, adapter, limiter, expected, budget/time.Duration(scale))
	wantAttempts := expected
	if count == graphInputs {
		wantAttempts = plan.WriteAttempts
	}
	if attempts := limiter.attempts.Load(); attempts != int64(wantAttempts) {
		t.Errorf("made %d attempts, want %d", attempts, wantAttempts)
	}
	posts := graph.Requests(fakegraph.RequestFilter{Route: postRoute, OnlyOK: true})
	if len(posts) != expected {
		t.Errorf("fake Graph recorded %d successful POSTs, want %d", len(posts), expected)
	}
	if count == graphInputs {
		t.Logf("B-THR-1 engine drain: %d writes, %d attempts, wall %s, scale %dx, production equivalent %s, maximum %s",
			expected, wantAttempts, elapsed, scale, elapsed*time.Duration(scale), budget)
	} else {
		t.Logf("L-GRAPH smoke: %d writes in %s; full budget unmeasured", expected, elapsed)
	}
}

func queueGraphInput(t *testing.T, graph *fakegraph.Server, st *store.Store, conv int64, item graphInput) int {
	t.Helper()
	rows := make([]store.OutMsg, 0, len(item.Parts)+1)
	for i, part := range item.Parts {
		body := "<p>" + strings.ReplaceAll(html.EscapeString(part), "\n", "<br>") + "</p>"
		payload := graphMessage(body)
		rows = append(rows, graphRow(t, fmt.Sprintf("%s.%d", item.ID, i), payload))
	}
	notice := graphMessage("<p>" + html.EscapeString(item.ID) + "</p>")
	if len(item.Card) != 0 {
		notice["body"].(map[string]string)["content"] += "<attachment id=\"card\"></attachment>"
		notice["attachments"] = []map[string]string{
			{"id": "card", "contentType": "application/vnd.microsoft.card.adaptive", "content": string(item.Card)},
		}
	} else {
		owner := graph.Owner()
		notice["body"].(map[string]string)["content"] += "<at id=\"0\">" + html.EscapeString(owner.DisplayName) + "</at>"
		notice["mentions"] = []map[string]any{{
			"id": 0, "mentionText": owner.DisplayName,
			"mentioned": map[string]any{"user": map[string]string{"id": owner.ID, "displayName": owner.DisplayName}},
		}}
	}
	rows = append(rows, graphRow(t, item.ID+".notify", notice))
	check(t, st.Update(func(tx *store.Tx) error {
		n, err := tx.Enqueue(conv, rows)
		if err == nil && n != len(rows) {
			return fmt.Errorf("queued %d of %d rows for %s", n, len(rows), item.ID)
		}
		return err
	}))
	return len(rows)
}

func graphMessage(content string) map[string]any {
	return map[string]any{"body": map[string]string{"content": content, "contentType": "html"}}
}

func graphRow(t *testing.T, key string, payload map[string]any) store.OutMsg {
	t.Helper()
	body, err := json.Marshal(payload)
	check(t, err)
	return store.OutMsg{DeliveryKey: key, Kind: store.OutNotice, Body: string(body)}
}
