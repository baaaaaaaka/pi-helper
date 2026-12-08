package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp turns/message_integrity_test.go
func TestProgressIntegrityUnderThrottleAndRestart(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "TURN-PROGRESS-INTEGRITY", harness.Options{
		Guarantees: []string{"R-1", "R-2", "F-TRN-15"}, Budget: 150 * time.Second,
		Title: "120 progress records remain complete and ordered through 429, merging and restart",
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "integrity")
	const records = 120
	token := s.Token("integrity")
	notes := progressNotes("RECORD", token, records)
	answer := "Finished " + s.Token("integrityanswer")
	fault := s.Graph.AddFault(fakegraph.Fault{Name: "progress-429", Method: "POST", ChatID: work.ID, Kind: fakegraph.FaultStatus,
		Status: 429, RetryAfter: time.Second, Times: 1, Match: func(r fakegraph.Request) bool { return strings.Contains(r.Body, notes[0]) }})
	playPiProgress(s, notes, answer)
	_, err := s.Graph.PostAsCoworker(work.ID, "A colleague joined this chat")
	testOK(t, err)
	post(s, work.ID, "@pi exercise progress "+token)
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, control.ID, token)
	checkProgress(s, work.ID, notes, answer)
	posts := countIn(s, work.ID, "RECORD-")
	s.Check("merging reduces progress to fewer than 30 posts and exercises 429", posts > 0 && posts < 30 &&
		fault.Fired() == 1, "1..29 posts and one 429", fmt.Sprint(posts, "/", fault.Fired()))
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, work.ID)
	checkProgress(s, work.ID, notes, answer)
}

func TestAcceptedProgressBatchCrashRecovery(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "TURN-PROGRESS-BATCH-CRASH", harness.Options{
		Guarantees: []string{"R-1", "R-2", "R-5"}, Budget: 150 * time.Second,
		Title: "a merged progress POST accepted before helper crash resolves once and keeps every member",
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "batch-crash")
	const records = 100
	token := s.Token("crashbatch")
	notes := progressNotes("BATCH", token, records)
	answer := "Done " + s.Token("crashfinal")
	match := func(r fakegraph.Request) bool {
		return strings.Contains(r.Body, notes[1]) && strings.Contains(r.Body, notes[2])
	}
	fault := s.Graph.AddFault(fakegraph.Fault{Name: "accepted-batch-held", Method: "POST", ChatID: work.ID,
		Kind: fakegraph.FaultAcceptedHold, Times: 1, Match: match})
	// Match the frozen fixture's separate first progress post before the held merged batch.
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, fakemodel.Text(notes[0]), fakemodel.ToolCall{Name: "bash", Arguments: `{"command":"true"}`})
	enqueue(s, gate, fakemodel.Text(notes[1]), fakemodel.ToolCall{Name: "bash", Arguments: `{"command":"true"}`})
	playPiProgress(s, notes[2:], answer)
	modelCount(s, records+1)
	post(s, work.ID, "Run progress batch "+token)
	awaitBarrier(s, gate)
	awaitMessage(s, work.ID, notes[0])
	gate.Release()
	s.Require("Graph accepts and holds a merged progress POST", commandLimit, func() (bool, string) {
		return fault.Fired() == 1 && countIn(s, work.ID, notes[2]) == 1, fmt.Sprint(fault.Fired())
	})
	modelRequest(s, records+1)
	awaitNativeFinal(s, work.ID, answer)
	s.CrashSUT()
	s.StartSUT()
	awaitMessage(s, work.ID, answer)
	checkProgress(s, work.ID, notes, answer)
}

func awaitNativeFinal(s *scenario, chat, answer string) {
	s.T.Helper()
	path := nativeWorkPath(s, chat)
	s.Require("Pi commits the final before the crash", commandLimit, func() (bool, string) {
		body, err := readDocument(path)
		return err == nil && strings.Contains(body, answer) && strings.Contains(body, "\"outcome\":\"completed\""), fmt.Sprint(err)
	})
}

// cxp turns/unphased_final_test.go
func TestUnphasedFinalPostedOnce(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "TURN-UNPHASED", harness.Options{
		Guarantees: []string{"F-TRN-15", "R-33", "R-2"}, Budget: 90 * time.Second,
		Title: "agent messages without a phase: intermediate ones are status, the last is posted once as the answer",
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "unphased")
	token := s.Token("unphased")
	notes := []string{"Looking at the build files " + s.Token("stepone"), "Running the unit tests " + s.Token("steptwo")}
	answer := "All tests pass now " + s.Token("answer")
	playPiProgress(s, notes, answer)
	post(s, work.ID, "Fix the failing tests "+token)
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, control.ID, token)
	checkProgress(s, work.ID, notes, answer)
	finals := s.SUTMessagesContaining(work.ID, answer)
	s.Check("the last message is never also a status", len(finals) == 1 && strings.Contains(finals[0].PlainText(), "Pi answer"),
		"one Pi answer", fmt.Sprint(finals))
	for _, step := range notes {
		msgs := s.SUTMessagesContaining(work.ID, step)
		s.Check("each intermediate message has a progress label", len(msgs) == 1 && strings.Contains(msgs[0].PlainText(), "Pi status"), "Pi status", fmt.Sprint(msgs))
	}
}

func playPiProgress(s *scenario, notes []string, final string) {
	s.T.Helper()
	modelCount(s, len(notes)+1)
	for _, note := range notes {
		enqueue(s, fakemodel.Text(note), fakemodel.ToolCall{Name: "bash", Arguments: "{\"command\":\"true\"}"})
	}
	enqueue(s, fakemodel.Text(final))
}

func progressNotes(prefix, token string, count int) []string {
	out := make([]string, count)
	for i := range out {
		out[i] = fmt.Sprintf("%s-%03d-%s", prefix, i, token)
	}
	return out
}

func checkProgress(s *scenario, chat string, notes []string, final string) {
	s.T.Helper()
	text := scenarioChatText(s, chat)
	last := -1
	var missing []string
	for _, note := range append(notes, final) {
		at := strings.Index(text, note)
		if at <= last || strings.Count(text, note) != 1 {
			missing = append(missing, note)
		}
		last = at
	}
	s.Check("each source record appears once and in order before the final", len(missing) == 0, "all progress followed by one final", fmt.Sprint(missing))
}
