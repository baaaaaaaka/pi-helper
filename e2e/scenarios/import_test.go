package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp dashboard/import_test.go
func TestImportTwiceAndAgainInANewChat(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "IMPORT-AGAIN", harness.Options{
		Guarantees: []string{"F-MIR-5", "F-MIR-6", "F-CTL-5"},
		Title:      "a second continue / publish-history posts nothing twice; a closed session continued anew gets its history once",
		Budget:     3 * time.Minute,
		NoStart:    true,
	})
	modelCount(s, 1)
	dir := s.Env.WorkDir(t, "again")
	local := seedLocalSession(s, 1, dir, historyStart(), "Sketch the parser", "Parser sketched", "Add error recovery", "Recovery added")

	s.StartSUT()
	control := readyControlChat(s)
	before := knownChats(s)
	post(s, control.ID, "continue "+local.id)
	first := waitNewWorkChat(s, before, "s001")
	_, ok := s.WaitSUTMessage(first.ID, "Import complete", commandLimit)
	s.Check("s001 gets the history", ok, "Import complete", strings.Join(s.Transcript(first.ID, 8), " | "))
	s.WaitSUTMessage(control.ID, "Published local Pi session as s001", commandLimit)
	expectCommand(s, control.ID, "continue "+local.id, "Already published as s001")
	s.Check("a second continue imports nothing", strings.Contains(lastSUT(s, control.ID), "No new local history was imported."), "No new local history was imported.", clip(lastSUT(s, control.ID), 300))

	expectCommand(s, first.ID, "helper publish-history", "No new visible local Pi history needed to be imported. This chat is ready.")
	seq := s.Graph.LastSeq()
	post(s, first.ID, "helper publish-history full")
	_, ok = replyAfter(s, first.ID, seq, "Full local Pi history is now up to date in this chat.", commandLimit)
	s.Check("`publish-history full` completes", ok, "Full local Pi history is now up to date in this chat.", strings.Join(s.Transcript(first.ID, 6), " | "))
	expectCommand(s, first.ID, "helper publish-history full", "Full local Pi history is already published to this chat.")
	expectCommand(s, first.ID, "!ph everything", "Usage: helper publish-history imports the pending backlog; helper publish-history full imports the complete local Pi history into this chat.")
	checkImportedOnce(s, first.ID, "Sketch the parser", "Parser sketched", "Add error recovery", "Recovery added")

	token := s.Token("teams-turn")
	answerPrompt(s, first.ID, "Please answer "+token, token)
	awaitMessage(s, control.ID, token)
	pollAfter(s, control.ID)
	expectCommand(s, first.ID, "helper close", "Session closed.")

	before = knownChats(s)
	post(s, control.ID, "continue "+local.id)
	second := waitNewWorkChat(s, before, "s002")
	_, ok = s.WaitSUTMessage(second.ID, "Import complete", commandLimit)
	s.Check("s002 gets the history", ok, "Import complete", strings.Join(s.Transcript(second.ID, 8), " | "))
	s.WaitSUTMessage(control.ID, "Published local Pi session as s002", commandLimit)
	pollAfter(s, control.ID)
	onceEach(s, second.ID, "s002", "Work chat created: s002", "Imported Pi session history", "Import complete")
	checkImportedOnce(s, second.ID, "Sketch the parser", "Parser sketched", "Add error recovery", "Recovery added", "Please answer "+token)
	n := len(answerPosts(s, second.ID, token))
	s.Check("s002 gets the answer of the turn s001 ran, once", n == 1, "1", fmt.Sprint(n))
	checkImportedOnce(s, first.ID, "Sketch the parser", "Recovery added")
}

func lastSUT(s *scenario, chatID string) string {
	msgs := s.SUTMessages(chatID)
	if len(msgs) == 0 {
		return ""
	}
	return harness.NormalizeSpace(msgs[len(msgs)-1].PlainText())
}

func TestImportSurvivesACrash(t *testing.T) {
	harness.Parallel(t)
	const turns = 40
	s := newScenario(t, "dashboard", "IMPORT-CRASH", harness.Options{
		Guarantees: []string{"F-MIR-5", "R-2"},
		Title:      "kill -9 in the middle of a history import, with a record accepted by Teams and unrecorded; after the restart every record is posted exactly once",
		Budget:     4 * time.Minute,
		// Leave room for multiple HTTP pages per accelerated logical read.
		Interval: 500 * time.Millisecond,
		NoStart:  true,
	})
	dir := s.Env.WorkDir(t, "long")
	var texts []string
	for i := 1; i <= turns; i++ {
		p, a := fmt.Sprintf("Long session prompt number %02d", i), fmt.Sprintf("Long session answer number %02d", i)
		texts = append(texts, p, a)
	}
	local := seedLocalSession(s, 1, dir, historyStart(), texts...)
	const held = "Long session answer number 05"
	hold := s.Graph.AddFault(fakegraph.Fault{Name: "import-record-accepted-hold", Kind: fakegraph.FaultAcceptedHold, Method: "POST", Times: 1,
		Match: func(r fakegraph.Request) bool { return strings.Contains(r.Body, held) }})

	s.StartSUT()
	control := readyControlChat(s)
	before := knownChats(s)
	post(s, control.ID, "continue "+local.id)
	work := waitNewWorkChat(s, before, "the import's chat")
	s.Require("a record of the import is accepted by Teams and held", commandLimit, func() (bool, string) {
		return hold.Fired() == 1 && countIn(s, work.ID, held) == 1, fmt.Sprintf("fired=%d, %d answers posted", hold.Fired(), countIn(s, work.ID, "Long session answer number"))
	})
	posted := countIn(s, work.ID, "Long session")
	complete := countIn(s, work.ID, "Import complete")
	s.Note("killed with %d of %d records posted, Import complete posted %d time(s)", posted, 2*turns, complete)
	s.Check("the kill comes in the middle of the import", posted < 2*turns && complete == 0, fmt.Sprintf("< %d records, no Import complete", 2*turns),
		fmt.Sprintf("%d records, %d Import complete", posted, complete))
	s.CrashSUT()
	s.StartSUT()
	_, ok := s.WaitSUTMessage(work.ID, "Import complete", 2*time.Minute)
	s.Check("the import finishes after the restart", ok, "Import complete", strings.Join(s.Transcript(work.ID, 6), " | "))
	s.WaitSUTMessage(control.ID, "Published local Pi session as s001", commandLimit)
	pollAfter(s, control.ID)
	checkImportedOnce(s, work.ID, texts...)
	onceEach(s, work.ID, "the imported chat", "Work chat created: s001", "Imported Pi session history", "Import complete")
	onceEach(s, control.ID, "the control chat", "✅ Work chat created: s001", "Published local Pi session as s001", "Delivery unconfirmed in s001")
	posts := 0
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Method: "POST", ChatID: work.ID}) {
		if strings.Contains(r.Body, held) {
			posts++
		}
	}
	s.Check("the held record is never posted again", posts == 1, "1 POST", fmt.Sprintf("%d POSTs", posts))
}
func onceEach(s *scenario, chat, label string, texts ...string) {
	for _, text := range texts {
		count := countIn(s, chat, text)
		s.Check(label+": "+text, count == 1, "1 copy", fmt.Sprint(count))
	}
}

func countIn(s *scenario, chat, text string) int {
	return len(s.SUTMessagesContaining(chat, text))
}
