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

// cxp notify/notify_burst_test.go
func TestNotify_BurstOfFinals(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "notify", "NOTIFY-BURST", harness.Options{
		Guarantees: []string{"owner-notify-every-final", "UX:附录A/消息"},
		Title:      "three finals at once in three work chats: three control-chat owner @mentions, one per final, none in work chats",
		Budget:     120 * time.Second,
		Golden:     harness.GoldenOptions{FinishedNotices: "three finals complete at once"},
	})
	tokens := [...]string{s.Token("burst1"), s.Token("burst2"), s.Token("burst3")}
	control := readyControlChat(s)
	var works [len(tokens)]fakegraph.ChatInfo
	var gates [len(tokens)]*fakemodel.Barrier
	seen := map[string]bool{}
	for i := range tokens {
		works[i], _ = newWorkChat(s, control, fmt.Sprintf("burst-%c", 'a'+i))
		gates[i] = fakemodel.NewBarrier()
		defer gates[i].Release()
	}
	for _, msg := range ownerMentions(s, nil) {
		seen[msg.ID] = true
	}
	for i, work := range works {
		enqueue(s, gates[i], fakemodel.Text(answerFor(tokens[i])))
		post(s, work.ID, "Burst question "+tokens[i])
		awaitBarrier(s, gates[i])
	}
	s.Check("three model streams are running before final delivery", s.Model.InFlight() == len(tokens), "3 active streams", fmt.Sprint(s.Model.InFlight()))
	for _, gate := range gates {
		gate.Release()
	}
	for i, work := range works {
		awaitMessage(s, work.ID, answerFor(tokens[i]))
		awaitMessage(s, control.ID, "Request: Burst question "+tokens[i])
	}
	checkBurstMentions(s, control.ID, tokens[:], ownerMentions(s, seen))
	modelCount(s, len(tokens))
}

func checkBurstMentions(s *scenario, control string, tokens []string, mentions []fakegraph.Message) {
	s.T.Helper()
	byToken := map[string]int{}
	for _, message := range mentions {
		named := 0
		for _, token := range tokens {
			if strings.Contains(message.PlainText(), token) {
				byToken[token]++
				named++
			}
		}
		s.Check("an owner @mention in the control chat names one final", message.ChatID == control && named == 1,
			"1 final in control chat", clip(message.PlainText(), 300))
	}
	for _, token := range tokens {
		s.Check("each final has one owner @mention: "+token, byToken[token] == 1, "1", fmt.Sprint(byToken[token]))
	}
	s.Check("one owner @mention per final", len(mentions) == len(tokens), fmt.Sprint(len(tokens)), fmt.Sprint(len(mentions)))
}
