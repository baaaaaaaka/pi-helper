package scenarios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/commands_test.go. The source fixture records 1,280 tokens for each turn.
func TestStats(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-STATS", harness.Options{
		Guarantees: []string{"cmd-stats", "UX:H2"},
		Title:      "`helper stats` / `stats` report token usage from the Codex rollouts",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "stats")
	first := askWork(s, control.ID, work.ID, "one")
	second := askWork(s, control.ID, work.ID, "two")
	checkModelProfile(s, 1, "probe", "medium")
	checkModelProfile(s, 2, "probe", "medium")
	waitOutboxSettled(s, entryStore(s))

	s.StopSUT()
	addStatsUsage(s, first, second)
	s.StartSUT()
	pollAfter(s, work.ID)
	got := expectCommand(s, work.ID, "helper stats", "STATS: Pi tokens", "Session: s001", "Latest request: completed")
	s.Check("the work chat reports native Pi usage by model and cost", inOrder(got, "🧮 TOTAL", "🧠 MAIN AGENT") &&
		strings.Contains(got, "2,560") && strings.Contains(got, "2,400") && strings.Contains(got, "fake/probe") &&
		strings.Contains(got, "model context window:") && strings.Contains(strings.ToLower(got), "cost") && !strings.Contains(got, "Tier") && !strings.Contains(got, "Rate limits"),
		"2,560 total, 2,400 input, fake/probe, cost", clip(got, 900))
	all := expectCommand(s, control.ID, "stats", "Scope: all Work chats", "🧮 ALL WORK CHATS", "s001", "2,560")
	s.Check("control stats hide native file paths", !strings.Contains(all, s.Env.PiHome), "no local session path", clip(all, 600))
}

func addStatsUsage(s *scenario, answers ...string) {
	s.T.Helper()
	paths, err := filepath.Glob(filepath.Join(s.Env.PiHome, "sessions", "*", "*.jsonl"))
	testOK(s.T, err)
	if len(paths) != 1 {
		s.T.Fatalf("expected one Pi session containing both answers, got %d", len(paths))
	}
	raw, err := readDocument(paths[0])
	testOK(s.T, err)
	var out strings.Builder
	n := 0
	for _, line := range strings.Split(strings.TrimSuffix(raw, "\n"), "\n") {
		updated, used := statsUsageLine(s.T, line, answers...)
		if used {
			n++
		}
		out.WriteString(updated)
		out.WriteByte('\n')
	}
	if n != len(answers) {
		s.T.Fatalf("expected %d fixture assistant messages, got %d", len(answers), n)
	}
	testOK(s.T, os.WriteFile(paths[0], []byte(out.String()), 0o600))
}

func statsUsageLine(t *testing.T, line string, answers ...string) (string, bool) {
	t.Helper()
	matched := slices.ContainsFunc(answers, func(token string) bool { return strings.Contains(line, answerFor(token)) })
	if !matched {
		return line, false
	}
	var record map[string]json.RawMessage
	testOK(t, json.Unmarshal([]byte(line), &record))
	var message map[string]json.RawMessage
	testOK(t, json.Unmarshal(record["message"], &message))
	if string(message["role"]) != `"assistant"` {
		return line, false
	}
	// The fake model has no usage field on its streaming API.
	message["usage"] = json.RawMessage(`{"input":1200,"output":80,"cacheRead":0,"cacheWrite":0,"totalTokens":1280,"cost":{"input":0.012,"output":0.008,"cacheRead":0,"cacheWrite":0,"total":0.02}}`)
	data, err := json.Marshal(message)
	testOK(t, err)
	record["message"] = data
	data, err = json.Marshal(record)
	testOK(t, err)
	return string(data), true
}
