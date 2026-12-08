package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/goal_cmds_test.go, with the R9 command response.
func TestGoalCommands(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "commands", "CMD-GOAL", harness.Options{
		Guarantees: []string{"cmd-goal", "UX:H1", "UX:R9"},
		Title:      "`helper goal [<objective>|active|pause]`; a divider separates message bodies from the active goal; `helper cancel` pauses the goal",
		Budget:     90 * time.Second,
	})
	modelCount(s, 7)
	run := s.Token("goalrun")
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "goal")
	checkGoalReply(s, work.ID, "helper goal")
	if _, ok := command(s, control.ID, "helper goal", "Wrong chat"); !ok {
		t.FailNow()
	}
	checkGoalAnswer(s, control.ID, work.ID, "before", "probe")
	objective := "Ship the quarterly report " + s.Token("objective")
	for _, suffix := range [...]string{"", " active", " " + objective, "", " active"} {
		checkGoalReply(s, work.ID, "helper goal"+suffix)
	}
	checkGoalAnswer(s, control.ID, work.ID, "withgoal", "probe")
	checkGoalDisabledDuringTurn(s, work.ID, run)
	checkGoalReply(s, work.ID, "helper goal")
	checkGoalAnswer(s, control.ID, work.ID, "paused", "probe")
	checkGoalReply(s, work.ID, "helper goal")
	checkGoalReply(s, work.ID, "helper goal active")
	expectCommand(s, work.ID, "helper cancel", "Nothing to cancel")
	checkGoalReply(s, work.ID, "helper goal")
	checkGoalReply(s, work.ID, "helper goal resume")
	checkGoalPauseDuringTurn(s, control.ID, work.ID)
	checkGoalReply(s, work.ID, "helper goal active")
	before := nativeWorkPath(s, work.ID)
	expectCommand(s, work.ID, "helper model use fake/quick low", "Model profile switched", "fake/quick")
	checkGoalReply(s, work.ID, "helper goal")
	checkGoalAnswer(s, control.ID, work.ID, "afterswitch", "quick")
	checkModelProfile(s, 7, "quick", "low")
	s.Check("model switch keeps the same session", nativeWorkPath(s, work.ID) == before, before, nativeWorkPath(s, work.ID))
	s.Check("the canceled request posts no late answer", countIn(s, work.ID, "LATE-ANSWER") == 0, "0", lastSUT(s, work.ID))
}

func checkGoalAnswer(s *scenario, control, chat, label, model string) {
	s.T.Helper()
	token := askWork(s, control, chat, label)
	posts := s.SUTMessagesContaining(chat, answerFor(token))
	const footer = "🔧 Helper: ✅ Pi finished responding."
	ok := len(posts) == 1
	got := lastSUT(s, chat)
	if ok {
		got = harness.NormalizeSpace(posts[0].PlainText())
		ok = strings.Contains(got, "🔧 Helper: model - fake/"+model+" "+footer) && !strings.Contains(got, "🎯")
	}
	s.Check("answer has the model line and no goal line", ok, "model line before the footer", got)
}

func checkGoalDisabledDuringTurn(s *scenario, chat, token string) {
	s.T.Helper()
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	progress := "Working through the goal " + token
	enqueue(s, fakemodel.Text(progress), sharedToolCall())
	enqueue(s, gate, fakemodel.Text("LATE-ANSWER-SHOULD-NOT-APPEAR "+token))
	post(s, chat, "Long job "+token)
	awaitBarrier(s, gate)
	message, seen := s.WaitSUTMessage(chat, progress, commandLimit)
	status := harness.NormalizeSpace(message.PlainText())
	s.Check("progress has neither goal nor model details", seen && !strings.Contains(status, "🎯") && !strings.Contains(status, "model - "), "progress only", status)
	expectCommand(s, chat, "helper cancel", "cancel requested for running turn", token, "No other prompts are queued.")
	awaitMessage(s, chat, "Pi request canceled.")
}

func checkGoalPauseDuringTurn(s *scenario, control, chat string) {
	s.T.Helper()
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	const token = "E2E-CMDGOAL-goalpause"
	enqueue(s, gate, fakemodel.Text("E2EANSWER goal pause did not stop "+token))
	post(s, chat, "Long job "+token)
	awaitBarrier(s, gate)
	checkGoalReply(s, chat, "helper goal pause")
	s.Check("goal pause leaves the ordinary request active", s.Model.InFlight() == 1, "one active request", fmt.Sprint(s.Model.InFlight()))
	gate.Release()
	awaitMessage(s, chat, "E2EANSWER goal pause did not stop "+token)
	awaitMessage(s, control, token)
}

func checkGoalReply(s *scenario, chat, input string) {
	s.T.Helper()
	seq := s.Graph.LastSeq()
	post(s, chat, input)
	const want = "<p><strong>🔧 Helper:</strong></p><p><code>helper goal</code> is not available in this helper version yet.</p>"
	s.Require("R9 unavailable response for "+input, commandLimit, func() (bool, string) {
		for _, msg := range s.SUTMessages(chat) {
			if msg.RequestSeq > seq {
				return strings.HasSuffix(msg.Content, want), clip(msg.Content, 400)
			}
		}
		return false, "no reply"
	})
}

// cxp commands/goal_artifacts_test.go
func TestGoalArtifactsUnavailable(t *testing.T) {
	harness.Parallel(t)
	t.Run("GoalRejectionAcrossRestart", testGoalArtifactRejection)
	s := newScenario(t, "commands", "GOAL-ARTIFACTS", harness.Options{
		Guarantees: []string{"F-RND-10", "R-37", "F-WRK-10", "UX:R9"},
		Title:      "native goal uploads survive restart, and a scheduled turn after fork uploads only to the child",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "goal-artifacts")
	seed := s.Token("seed")
	answerPrompt(s, work.ID, "Prepare a report "+seed, seed)
	awaitMessage(s, control.ID, seed)
	parentDir := goalArtifactDir(s, 1)
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, work.ID)

	fork := requestFork(s, work.ID, "helper fork")
	verifyForkHistory(s, fork.ID, work.ID, control.ID, "Prepare a report "+seed, answerFor(seed))
	s.Check("fork history uploads no files", len(s.Graph.OutboundFiles(fork.ID)) == 0, "0 uploads", fmt.Sprint(s.Graph.OutboundFiles(fork.ID)))
	child := s.Token("child")
	answerPrompt(s, fork.ID, "Prepare a new report "+child, child)
	awaitMessage(s, control.ID, child)
	childDir := goalArtifactDir(s, 2)
	if childDir == parentDir {
		t.Fatal("the child must have its own conversation output directory")
	}
	checkForkArtifact(s, fork.ID, work.ID, childDir)
}

func testGoalArtifactRejection(t *testing.T) {
	t.Helper()
	s := newScenario(t, "commands", "PI-GOAL-ARTIFACTS-REJECTION", harness.Options{
		Guarantees: []string{"UX:R9"},
		Title:      "goal commands produce no model requests or uploads before or after a restart",
		Golden:     harness.GoldenOptions{Skip: "The explicit Pi goal-refusal probe has no corresponding cxp interaction."},
	})
	modelCount(s, 0)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "goal-artifacts")
	checkGoalReply(s, work.ID, "helper goal Prepare a report")
	waitOutboxSettled(s, entryStore(s))
	s.StopSUT()
	s.StartSUT()
	pollAfter(s, work.ID)
	checkGoalReply(s, work.ID, "helper goal active")
	s.Check("goal requests produce no uploaded artifacts", len(s.Graph.DriveItems()) == 0, "0 uploads", fmt.Sprint(len(s.Graph.DriveItems())))
}

func goalArtifactDir(s *scenario, seq int) string {
	s.T.Helper()
	prompt := modelPrompt(s, modelRequest(s, seq))
	_, rest, found := strings.Cut(prompt, "write them under this local directory:\n")
	dir, _, _ := strings.Cut(rest, "\n")
	rel, err := filepath.Rel(s.Env.Root, dir)
	testOK(s.T, err)
	if !found || !filepath.IsLocal(rel) || rel == "." || !strings.Contains(prompt, `"version":2`) {
		s.T.Fatalf("model prompt must advertise the v2 output directory inside the scenario, got %q", dir)
	}
	return dir
}

func checkForkArtifact(s *scenario, child, parent, dir string) {
	s.T.Helper()
	const manifest = `{"version":2,"files":[{"path":"delivery-scheduled.txt","name":"report.txt"}]}`
	report := artifactFixture{"report.txt", "delivery-scheduled.txt", []byte("scheduled report")}
	testOK(s.T, os.MkdirAll(dir, 0o700))
	testOK(s.T, os.WriteFile(filepath.Join(dir, report.file), report.data, 0o600))
	waitOutboxSettled(s, entryStore(s))
	checkpoint := nativeWorkPath(s, child)
	appendScheduledPiTurn(s, checkpoint, "Check today's report", "Scheduled report is ready.\n\n```codex-helper-artifacts\n"+manifest+"\n```")
	awaitMessage(s, child, "Scheduled report is ready.")
	onceEach(s, child, "scheduled child input", "Scheduled task started")
	checkArtifact(s, child, report, report.name, "put")
	s.Check("the local child turn uploads nothing to the parent", len(s.Graph.OutboundFiles(parent)) == 0, "0 uploads", fmt.Sprint(s.Graph.OutboundFiles(parent)))
	for _, chat := range [...]string{child, parent} {
		leaks := countIn(s, chat, manifest) + countIn(s, chat, "Some files could not be attached")
		s.Check("the attachment manifest and failures stay out of Teams", leaks == 0, "0 visible messages", fmt.Sprint(leaks))
	}
}

func appendScheduledPiTurn(s *scenario, path, prompt, answer string) {
	s.T.Helper()
	at := s.Opts.Now()
	base := uint32(at.UnixNano())
	promptID, markID, finalID := fmt.Sprintf("%08x", base), fmt.Sprintf("%08x", base+1), fmt.Sprintf("%08x", base+2)
	input, kind := seedLocalMessage(at, promptID, piLeafID(s, path), prompt, 0)
	marker := map[string]any{
		"type": "custom", "customType": "pih.input", "id": markID, "parentId": promptID, "timestamp": at,
		"data": map[string]string{"source": "scheduled", "entryId": promptID, "inputId": markID},
	}
	output, finalKind := seedLocalMessage(at, finalID, markID, answer, 1)
	var records []byte
	for _, row := range [...]map[string]any{input, marker, output} {
		records = append(records, encodePiEntry(s, row)...)
	}
	appendPiBytes(s, path, records)
	s.TrackHistory(path, harness.HistoryRecord{At: at, Kind: kind, Text: prompt},
		harness.HistoryRecord{At: at, Kind: finalKind, Text: answer})
}
