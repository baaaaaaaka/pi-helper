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

// cxp chats/r43_group_chat_test.go
func TestR43_GroupChatAudience(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "R-43", harness.Options{
		Guarantees: []string{"R-43", "R-3", "UX:A6"},
		Title:      "2-member work chat: plain text ignored, @codex runs once with a quoted ACK and the final only",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r43")
	// Make the helper see the chat as a 1:1 work chat first (as in real use
	// before a colleague is invited).
	warm := s.Token("warm")
	answerPrompt(s, work.ID, "First solo request "+warm, warm)
	awaitMessage(s, control.ID, warm)

	if err := s.Graph.AddCoworker(work.ID); err != nil {
		t.Fatal(err)
	}
	addedAt := s.Graph.LastSeq()
	plainCo, plainOwner, mention := s.Token("coplain"), s.Token("ownerplain"), s.Token("mention")
	if _, err := s.Graph.PostAsCoworker(work.ID, "Just chatting with you here "+plainCo); err != nil {
		t.Fatal(err)
	}
	post(s, work.ID, "Sure, talk later "+plainOwner)
	enqueue(s, fakemodel.Text(answerFor(mention)))
	mentionMsg, err := s.Graph.PostAsCoworker(work.ID, "@pi please summarise the build log "+mention)
	if err != nil {
		t.Fatal(err)
	}
	awaitMessage(s, work.ID, answerFor(mention))
	awaitMessage(s, control.ID, mention)
	// Plain messages must stay ignored: give the helper several more polls.
	s.WaitPolled(work.ID, s.Graph.LastSeq(), 20*time.Second)

	tr := s.Transcript(work.ID, 20)
	nCo, nOwner, nMention := countPrompts(s, plainCo), countPrompts(s, plainOwner), countPrompts(s, mention)
	s.Check("R-43 coworker plain text starts no turn", nCo == 0, "0 turns", fmt.Sprint(nCo), tr...)
	s.Check("R-43 owner plain text in a group chat starts no turn", nOwner == 0, "0 turns", fmt.Sprint(nOwner))
	s.Check("R-43/R-3 @pi message starts exactly one turn", nMention == 1, "1 turn", fmt.Sprint(nMention))

	checkGroupAudience(s, work.ID, addedAt, mentionMsg.ID)
}

func checkGroupAudience(s *scenario, chatID string, addedAt int64, mentionID string) {
	var quoted, plainAck int
	var after []string
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Method: "POST", ChatID: chatID, Since: addedAt}) {
		if r.Route == "POST /chats/{chat}/messages/replyWithQuote" && strings.Contains(r.Body, mentionID) {
			quoted++
		}
	}
	for _, m := range s.SUTMessages(chatID) {
		if m.RequestSeq <= addedAt {
			continue
		}
		text := harness.NormalizeSpace(m.PlainText())
		after = append(after, clip(text, 90))
		if strings.Contains(text, "Request accepted") && len(m.QuotedIDs) == 0 {
			plainAck++
		}
	}
	s.Check("R-43 the ACK quotes the @pi request", quoted == 1 && plainAck == 0, "1 quoted ACK, 0 unquoted", fmt.Sprintf("quoted=%d unquoted=%d", quoted, plainAck))
	status := 0
	for _, t := range after {
		if strings.Contains(t, "E2EANSWER") {
			continue // the final itself (may carry a closing line)
		}
		low := strings.ToLower(t)
		if strings.Contains(low, "now running") || strings.Contains(low, "still queued") || strings.Contains(low, "finished responding") || strings.Contains(low, "working on") {
			status++
		}
	}
	s.Check("R-43 status/progress is suppressed in the group chat", status == 0, "0 status messages after the coworker joined", fmt.Sprintf("%d; SUT messages after join: %q", status, after))
}
