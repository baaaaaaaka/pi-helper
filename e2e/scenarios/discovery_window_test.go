package scenarios

import (
	"fmt"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp lifecycle/discovery_window_test.go
func TestDiscoveryHasNoWindow(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "lifecycle", "NO-WINDOW", harness.Options{
		Guarantees: []string{"F-MIR-3", "R-9", "R-2"},
		Title:      "after an outage, sessions updated 20, 121 and 200 days ago are each mirrored once (no window)",
		Budget:     120 * time.Second,
	})
	control := readyControlChat(s)
	waitMirrorReady(s)
	probe := "Probe answer " + s.Token("probe")
	at := time.Now().UTC()
	local, records := createLocalSession(s, 10, s.Env.WorkDir(t, "probe-1"), at, "", "Probe session", probe)
	// Both records are written in the same batch while the helper is running.
	for i := range records {
		records[i].At = at
	}
	s.TrackHistory(local.path, records...)
	s.Require("local history watcher ready", commandLimit, func() (bool, string) {
		return len(chatsWithSUTText(s, probe)) == 1, "no mirrored probe"
	})
	pollAfter(s, control.ID)
	s.StopSUT()
	now := dashboardFixtureTime()
	type aged struct {
		days   int
		answer string
	}
	sessions := []*aged{{days: 20}, {days: 121}, {days: 200}}
	for i, a := range sessions {
		at := now.Add(-time.Duration(a.days) * 24 * time.Hour)
		a.answer = s.Token(fmt.Sprintf("aged%d", a.days))

		seedLocalSession(s, i+1, s.Env.WorkDir(t, fmt.Sprintf("aged-%d", a.days)), at, fmt.Sprintf("Session from %d days ago", a.days), "Old answer "+a.answer)
	}
	s.StartSUT()
	s.Poll(45*time.Second, func() bool {
		for _, a := range sessions {
			if len(chatsWithSUTText(s, a.answer)) == 0 {
				return false
			}
		}
		return true
	})
	for _, a := range sessions {
		chats := chatsWithSUTText(s, a.answer)
		copies := 0
		for _, c := range chats {
			copies += len(s.SUTMessagesContaining(c.ID, a.answer))
		}
		s.Check(fmt.Sprintf("session updated %d days ago is mirrored once", a.days), len(chats) == 1 && copies == 1,
			"1 chat, 1 copy", fmt.Sprintf("%d chats, %d copies (45 s after restart)", len(chats), copies))
	}
	s.Check("discovery never runs Codex", len(s.Model.RequestTimes()) == 0, "0 Codex calls", fmt.Sprint(len(s.Model.RequestTimes())))
}
func chatsWithSUTText(s *scenario, text string) []fakegraph.ChatInfo {
	var out []fakegraph.ChatInfo
	for _, chat := range s.Graph.Chats() {
		if len(s.SUTMessagesContaining(chat.ID, text)) > 0 {
			out = append(out, chat)
		}
	}
	return out
}
