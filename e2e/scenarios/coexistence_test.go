package scenarios

import (
	"fmt"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

func TestPiControlLeavesExistingCodexChatAlone(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "COEXISTENCE", harness.Options{
		Guarantees: []string{"UX:K1", "UX:K2"},
		Title:      "pih starts its own Teams control chat beside an existing cxp chat",
		NoStart:    true,
		Golden:     harness.GoldenOptions{Skip: "Pi-specific contract with no corresponding cxp golden"},
	})
	modelCount(s, 1)
	old := s.Graph.CreateMeetingChatAsUser("🏠 Codex Control - e2ehost")
	seed := "<!-- codex-helper-outbox:coexistence --><p>Codex control chat is ready.</p>"
	_, err := s.Graph.PostAsOtherHelper(old.ID, seed)
	testOK(t, err)
	post(s, old.ID, "new "+s.Env.WorkDir(t, "old-codex-request"))
	s.StartSUT()
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "pih")
	token := s.Token("pi")
	answerPrompt(s, work.ID, "Question for Pi "+token, token)
	awaitMessage(s, control.ID, token)
	s.Check("K2 Pi uses its own control chat and started only its own work chat", len(s.Graph.Chats()) == 3 && control.ID != old.ID,
		"3 chats including distinct Codex and Pi control chats", fmt.Sprint(s.Graph.Chats()))
	oldRequests := s.Graph.Requests(fakegraph.RequestFilter{ChatID: old.ID})
	s.Check("K1 Pi does not poll or post to cxp's control chat", len(oldRequests) == 0, "0 requests selecting the cxp chat", fmt.Sprint(oldRequests))
	messages := s.Graph.Messages(old.ID)
	s.Check("K1 existing cxp messages remain intact", len(messages) == 2 && messages[0].Content == seed && messages[1].PatchCount == 0,
		"two unedited messages", fmt.Sprint(messages))
	const oldMarker = "<!-- codex-helper-outbox:"
	for _, m := range s.SUTMessages(work.ID) {
		if strings.Contains(m.Content, oldMarker) {
			t.Errorf("Pi work message contains a cxp marker (%s)", m.ID)
		}
	}
}
