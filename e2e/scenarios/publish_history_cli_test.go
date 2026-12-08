package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp dashboard/cli_chat_test.go
func TestPublishHistoryCLI(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "PUBLISH-HISTORY-CLI", harness.Options{
		Guarantees: []string{"F-MIR-6"},
		Title:      "`cxp teams chat publish-history s001 --full --yes`: posts what is missing, then \"already published\"; --force replays once more",
		Budget:     5 * time.Minute,
		NoStart:    true,
	})
	records := []string{"Draft the schema", "Schema drafted", "Index the table", "Table indexed"}
	local := seedLocalSession(s, 1, s.Env.WorkDir(t, "publish"), dashboardFixtureTime(), records...)
	s.StartSUT()
	control := readyControlChat(s)
	before := knownChats(s)
	post(s, control.ID, "continue "+local.id)
	work := waitNewWorkChat(s, before, "s001")
	awaitMessage(s, work.ID, "Import complete")
	waitOutboxSettled(s, entryStore(s))

	for _, c := range [...]struct {
		args []string
		want string
	}{
		{[]string{"s001", "--yes"}, "publishing complete local history requires --full"},
		{[]string{"s001", "--full"}, "publishing local history sends messages to Teams; rerun with --yes"},
		{[]string{"s999", "--full", "--yes"}, `Teams session not found for "s999"`},
	} {
		out, code := publishHistory(s, c.args...)
		s.Check("publish-history refuses "+strings.Join(c.args, " "), code != 0 && strings.Contains(out, c.want), c.want, out)
	}
	from := s.Graph.LastSeq()
	out, code := publishHistory(s, "s001", "--full", "--yes")
	s.Check("CLI reports the history published", code == 0 && strings.Contains(out, "Full local Pi history published to the selected Teams chat."), "published", out)
	replyAfter(s, work.ID, from, "Full local Pi history is now up to date in this chat.", commandLimit)
	waitOutboxSettled(s, entryStore(s))
	onceEach(s, work.ID, "s001 after publish-history --full", records...)

	out, code = publishHistory(s, "s001", "--full", "--yes")
	s.Check("second CLI request reports already published", code == 0 && strings.Contains(out, "Full local Pi history is already published to this Teams chat."), "already published", out)
	assertForcedHistory(s, work.ID, records)
}

func publishHistory(s *scenario, args ...string) (string, int) {
	s.T.Helper()
	return s.RunCLI(commandLimit, append([]string{"teams", "chat", "publish-history"}, args...)...)
}

func assertForcedHistory(s *scenario, chat string, records []string) {
	s.T.Helper()
	from := s.Graph.LastSeq()
	out, code := publishHistory(s, "s001", "--full", "--force", "--yes")
	s.Check("--force replays the history", code == 0 && strings.Contains(out, "Full local Pi history published to the selected Teams chat."), "published", out)
	replyAfter(s, chat, from, "Full local Pi history is now up to date in this chat.", commandLimit)
	waitOutboxSettled(s, entryStore(s))
	for _, text := range records {
		n := 0
		for _, m := range s.SUTMessagesContaining(chat, text) {
			if m.RequestSeq > from && !strings.Contains(m.PlainText(), "Imported Pi session history") {
				n++
			}
		}
		s.Check("--force posts the record once: "+text, n == 1, "1", fmt.Sprint(n))
	}
	requests := s.Graph.Requests(fakegraph.RequestFilter{Instance: "pih-cli"})
	s.Check("the CLI uses the helper instead of contacting Graph", len(requests) == 0, "0 Graph requests", fmt.Sprint(len(requests)))
}
