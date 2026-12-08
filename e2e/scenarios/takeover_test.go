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

// cxp sharedhome/takeover_test.go (TAKEOVER-KILLED).
func TestTakeoverAfterOwnerKilled(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "sharedhome", "TAKEOVER-KILLED", harness.Options{
		Guarantees: []string{"F-XM-1", "R-1", "UX:附录A/服务与运维"},
		Title:      "shared home: the owner is killed; the standby on another host takes over within the stale bound plus the quiet wait, announces it once and answers a prompt posted meanwhile once",
		Budget:     90 * time.Second,
		Seam:       harness.Seam{Hostname: "host-a", Knobs: map[string]string{"Takeover": "3s"}},
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "killed")
	first := s.Token("first")
	answerPrompt(s, work.ID, "Owner A answers "+first, first)
	awaitMessage(s, control.ID, first)
	awaitFirstOwnerTitle(s, work.ID, first)
	b := s.NewPeer("B", harness.PeerOptions{Seam: harness.Seam{Hostname: "host-b"}})
	testOK(t, b.Start(t.Context()))
	s.Require("B is waiting for the owner lease", commandLimit, func() (bool, string) {
		return strings.Contains(b.Output(), "Teams lease:"), clip(b.Output(), 400)
	})
	reqs := s.Graph.Requests(fakegraph.RequestFilter{Instance: b.Instance()})
	s.Check("B sends no Graph requests while standing by", len(reqs) == 0, "0 requests", fmt.Sprint(reqs))
	s.CrashSUT()
	held := s.Token("held")
	enqueue(s, fakemodel.Text(answerFor(held)))
	post(s, work.ID, "After A was killed "+held)
	awaitMessage(s, work.ID, answerFor(held))
	finals := s.SUTMessagesContaining(work.ID, answerFor(held))
	s.Check("B processes the waiting task once", len(finals) == 1 && finals[0].Instance == b.Instance(), "1 final from B", fmt.Sprint(finals))
	awaitMessage(s, control.ID, held)
	notices := s.SUTMessagesContaining(control.ID, "The helper now runs on")
	s.Check("the control chat announces the new host once", len(notices) == 1 && strings.Contains(notices[0].PlainText(), "host-b"),
		"1 notice naming host-b", fmt.Sprint(notices))
	st := s.RunCLIAs(commandLimit, harness.CLIAs{Hostname: "host-a", Poll: true}, "teams", "status")
	owner := statusLine(st.Stdout, "Owner: ")
	s.Check("status on the old host names the new owner", st.Code == 0 && strings.HasPrefix(owner, "Owner: host-b (pid ") &&
		strings.HasSuffix(owner, ") (live)"), "Owner: host-b (pid …) (live)", st.Combined)
}

func awaitFirstOwnerTitle(s *scenario, chat, token string) {
	s.T.Helper()
	want := "💬 e2ehost - Owner A answers " + token
	s.Require("A renames the chat before being killed", commandLimit, func() (bool, string) {
		current, ok := s.Graph.Chat(chat)
		return ok && current.Topic == want, current.Topic
	})
}
