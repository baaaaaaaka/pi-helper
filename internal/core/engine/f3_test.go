package engine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestPagedReadBudgetHoldsAfterActivityScan(t *testing.T) {
	t.Parallel()
	e := priorityEngine()
	now := time.Unix(10_000, 0)
	chat := e.addConv(1, &convState{
		nextRead: now.Add(time.Second), pageReadAfter: afterPagedRead(now, 2),
	})
	e.markScanned([]channel.ChatActivity{{Chat: chat.chat, LastID: "new", Last: now}}, now, now)
	if !chat.scanDue || !chat.nextRead.Equal(now) {
		t.Fatal("the activity scan did not record the new message")
	}
	ready := now.Add(200 * time.Millisecond)
	if got := e.untilNextRead(now); got != ready.Sub(now) {
		t.Fatalf("receiver wake in %v, want %v", got, ready.Sub(now))
	}
	if due := e.dueReads(ready.Add(-time.Nanosecond)); len(due) != 0 {
		t.Fatalf("scheduled paged chat before the budget recovered: %v", due)
	}
	if due := e.dueReads(ready); !slices.Equal(due, []int64{chat.id}) {
		t.Fatalf("scheduled %v after budget recovered, want %d", due, chat.id)
	}
}

func TestModelCommandSyntaxBeforeCatalog(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, arg, text string
		action          modelAction
	}{
		{store.KindControl, "default", "Global defaults moved to the Control-only", modelReply},
		{store.KindControl, "fork fake/quick", "Model commands:", modelReply},
		{store.KindControl, "use", "model use", modelReply},
		{store.KindControl, "status", "", modelStatus},
		{store.KindControl, "what models are available", "", modelList},
		{store.KindControl, "switch fake/quick", "fake/quick", modelUse},
		{store.KindControl, "reset", "", modelReset},
		{store.KindWork, "fork fake/quick", "fake/quick", modelFork},
		{store.KindWork, "set fake/quick", "Work chat model commands:", modelReply},
	} {
		t.Run(tc.kind+"/"+tc.arg, func(t *testing.T) {
			action, value := parseModelChatCommand(tc.kind, tc.arg)
			if action != tc.action || !strings.Contains(value, tc.text) {
				t.Fatalf("got (%v, %q), want action %v and %q", action, value, tc.action, tc.text)
			}
		})
	}
}

func BenchmarkModelCommandSyntax(b *testing.B) {
	for b.Loop() {
		action, _ := parseModelChatCommand(store.KindControl, "fork fake/quick")
		if action != modelReply {
			b.Fatal(action)
		}
	}
}

func BenchmarkPagedReadDue(b *testing.B) {
	now := time.Unix(10_000, 0)
	cs := convState{nextRead: now}
	for b.Loop() {
		cs.pageReadAfter = afterPagedRead(now, 2)
		if cs.readDue().Equal(now) {
			b.Fatal("missing page spacing")
		}
	}
}
