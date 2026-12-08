package catalog_test

import (
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/catalog"
)

func TestWorkChatNotices(t *testing.T) {
	c := load(t)
	const dir = "/work/pih"
	created := c.WorkChatCreated("s002", dir)
	if created.Label != "🔧 Helper" || created.Markdown != "Work chat created: s002.\nWorking directory: "+dir {
		t.Fatalf("created notice = %+v", created)
	}
	ready := c.WorkChatReady("s002", dir, "", "")
	want := strings.Join([]string{
		"💬 Work chat is ready.",
		"Send a task in this chat. Pi will start automatically and continue this session.",
		"Status: waiting for your first task.",
		"Session: s002",
		"Project: pih",
		"Working directory: " + dir,
		"Commands: `helper status` or `!status`, `helper stats`, `helper help`, `helper close` to close this Pi session in Teams.",
		"Need more details? Send `helper status`.",
		"Model: Pi default",
		"Reasoning effort: model default",
	}, "\n")
	if ready.Label != "🔧 Helper" || ready.Markdown != want {
		t.Fatalf("ready notice:\n%+v\nwant body:\n%s", ready, want)
	}
	ready = c.WorkChatReady("s003", "", "provider/Codex", "high")
	if !strings.HasSuffix(ready.Markdown, "\nModel: provider/Codex\nReasoning effort: high") ||
		strings.Contains(ready.Markdown, "Working directory:") {
		t.Fatalf("ready notice with an explicit model = %+v", ready)
	}
}

func TestAnswerAndQueueDocuments(t *testing.T) {
	c := load(t)
	markdown := "Codex remains in agent output. <m>x^2</m>"
	answer := c.Answer(markdown)
	if answer.Markdown != markdown || answer.Label != "🤖 ✅ Pi answer" || !answer.Math ||
		answer.FooterLabel != "🔧 Helper" || answer.Footer != "✅ Pi finished responding." || answer.Mention {
		t.Fatalf("answer document = %+v", answer)
	}
	queue := c.Queued(catalog.RunningRequest, "  fix\n `tests` ", 2)
	want := "⏳ **Queued.** Your request will run after the current one finishes, behind 2 other queued requests.\n\n" +
		"**Running now:** fix 'tests'\n\nTo cancel it: `helper cancel` (cancels the newest queued request). " +
		"To interrupt the running one: `helper cancel running`."
	if queue.Label != "🔧 Helper" || queue.Markdown != want || queue.Math {
		t.Fatalf("queue document = %+v", queue)
	}
}

func TestFormatAcceptsDuration(t *testing.T) {
	c := load(t)
	text, err := c.Format("scheduled.native-wait.waiting-for-up-to-new-input", 2*time.Minute)
	if err != nil || text != "Waiting for up to 2m0s. New input can end the wait early." {
		t.Fatalf("scheduled wait text = %q, %v", text, err)
	}
}

func TestFormatRejectsInvalidCalls(t *testing.T) {
	c := load(t)
	for _, tc := range []struct {
		id   catalog.ID
		args []any
	}{
		{"missing.message", nil},
		{catalog.FormulaAlt, []any{"unexpected"}},
		{catalog.PartLabel, []any{1}},
		{catalog.PartLabel, []any{1, "2"}},
	} {
		if text, err := c.Format(tc.id, tc.args...); err == nil {
			t.Errorf("Format(%q, %v) = %q, want error", tc.id, tc.args, text)
		}
	}
}

func load(t *testing.T) *catalog.Catalog {
	t.Helper()
	c, err := catalog.New()
	if err != nil {
		t.Fatal(err)
	}
	return c
}
