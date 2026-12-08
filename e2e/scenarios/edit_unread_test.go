package scenarios

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp edits/titles_test.go
func TestUnreadMark(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-UNREAD", harness.Options{
		Guarantees: []string{"F-TRN-1"},
		Title:      "each answer marks its chat unread from that answer on, once; caught-up records make no mark, rename or edit",
		Budget:     150 * time.Second,
	})
	modelCount(s, 2)
	readyMirror(s)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "unread")
	t1 := askWork(s, control.ID, work.ID, "one")
	t2 := askWork(s, control.ID, work.ID, "two")
	checkUnreadMarks(s, work.ID, control.ID, t1, t2)
	checkCatchupDoesNotMarkUnread(s, control.ID)
}

func checkUnreadMarks(s *scenario, work, control, t1, t2 string) {
	pollAfter(s, work)
	marks := s.Graph.Requests(fakegraph.RequestFilter{Route: "POST /chats/{chat}/markChatUnreadForUser", ChatID: work})
	var got []string
	for _, r := range marks {
		var body struct {
			At string `json:"lastMessageReadDateTime"`
		}
		testOK(s.T, json.Unmarshal([]byte(r.Body), &body))
		got = append(got, body.At)
	}
	var want []string
	for _, tok := range []string{t1, t2} {
		m := answerMessage(s, work, tok)
		want = append(want, m.Created.Add(-time.Millisecond).UTC().Format(time.RFC3339Nano))
	}
	same := len(got) == len(want)
	for i := 0; same && i < len(got); i++ {
		g, err1 := time.Parse(time.RFC3339Nano, got[i])
		w, err2 := time.Parse(time.RFC3339Nano, want[i])
		same = err1 == nil && err2 == nil && g.Equal(w)
	}
	s.Check("each answer marks the chat unread once, from that answer on", same, fmt.Sprintf("%v", want), fmt.Sprintf("%v", got))
	ctl := s.Graph.Requests(fakegraph.RequestFilter{Route: "POST /chats/{chat}/markChatUnreadForUser", ChatID: control})
	s.Check("the control chat is not marked unread", len(ctl) == 0, "0", fmt.Sprint(len(ctl)))
}

func checkCatchupDoesNotMarkUnread(s *scenario, control string) {
	s.StopSUT()
	old := s.Token("old")
	seedLocalSession(s, 2, s.Env.WorkDir(s.T, "caught-up"), dashboardFixtureTime(), "Earlier local work", "Old answer "+old)
	from := s.Graph.LastSeq()
	s.StartSUT()
	var caught fakegraph.ChatInfo
	s.WaitFor("caught-up session mirrored", 45*time.Second, func() (bool, string) {
		cs := chatsWithSUTText(s, old)
		if len(cs) == 1 {
			caught = cs[0]
			return true, ""
		}
		return false, fmt.Sprintf("%d chats", len(cs))
	})
	if caught.ID != "" {
		pollAfter(s, caught.ID)
	}
	awaitMessage(s, control, "New local Pi chats (1)")
	writes := 0
	for _, rq := range s.Graph.Requests(fakegraph.RequestFilter{ChatID: caught.ID, Since: from}) {
		if rq.Route == "POST /chats/{chat}/markChatUnreadForUser" || rq.Route == "PATCH /chats/{chat}" || rq.Route == "PATCH /chats/{chat}/messages/{message}" {
			writes++
		}
	}
	s.Check("caught-up records make no unread mark, rename or edit", caught.ID != "" && writes == 0, "0", fmt.Sprint(writes))
}

func answerMessage(s *scenario, chat, token string) fakegraph.Message {
	var out fakegraph.Message
	for _, m := range s.SUTMessages(chat) {
		if strings.Contains(m.PlainText(), "answer for "+token) {
			out = m
		}
	}
	return out
}
