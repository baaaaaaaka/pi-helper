package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp restart/progress_catchup_test.go
func TestCatchUpKeepsCommentaryAndCompaction(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "restart", "MIR-PROGRESS-CATCHUP", harness.Options{
		Guarantees: []string{"F-MIR-4", "R-1", "R-2"},
		Title:      "Pi progress written while the helper is stopped is caught up before the answer, once",
		Budget:     90 * time.Second,
	})
	control := readyControlChat(s)
	start := dashboardFixtureTime()
	local := seedLocalSession(s, 1, s.Env.WorkDir(t, "progress-catchup"), start)
	first := s.Token("liveanswer")
	appendHistoricalProgressTurn(s, local.path, start, 1, "A local prompt", "live commentary", "live answer "+first)
	work := waitMirrorAnswer(s, first)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()

	prompt := "history prompt " + s.Token("oldprompt")
	progress := "history progress " + s.Token("oldprogress")
	answer := "history answer " + s.Token("oldanswer")
	at := start.Add(time.Minute)
	appendHistoricalProgressTurn(s, local.path, at, 5, prompt, progress, answer)
	appendPiBytes(s, local.path, encodePiEntry(s, map[string]any{
		"type": "compaction", "id": "00000009", "parentId": "00000008", "timestamp": at,
		"summary": "Private compacted context", "firstKeptEntryId": "00000005", "tokensBefore": 10,
	}))
	s.StartSUT()
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, work.ID, "Context compacted")
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, control.ID)
	pollAfter(s, work.ID)
	var text strings.Builder
	for _, m := range s.SUTMessages(work.ID) {
		text.WriteString(m.PlainText())
		text.WriteByte('\n')
	}
	got := text.String()
	s.Check("history keeps prompt, progress, and answer in order across restarts",
		inOrder(got, prompt, progress, answer) && strings.Count(got, prompt) == 1 &&
			strings.Count(got, progress) == 1 && strings.Count(got, answer) == 1,
		"one copy of each in order", fmt.Sprint(s.Transcript(work.ID, 12)))
	s.Check("compaction notice is sent once and omits its private summary",
		strings.Count(got, "Context compacted") == 1 && !strings.Contains(got, "Private compacted context"),
		"one notice without the summary", fmt.Sprint(s.Transcript(work.ID, 12)))
}

func appendHistoricalProgressTurn(s *scenario, path string, at time.Time, id int, prompt, progress, answer string) {
	user := piEntry(at, id, prompt)
	if id == 1 {
		user["parentId"] = nil
	}
	step := piEntry(at, id+1, progress)
	step["message"].(map[string]any)["stopReason"] = "toolUse"
	final := piEntry(at, id+3, answer)
	final["parentId"] = step["id"]
	for _, row := range [...]map[string]any{user, step, final} {
		appendPiBytes(s, path, encodePiEntry(s, row))
	}
}
