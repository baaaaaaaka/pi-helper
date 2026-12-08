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

// cxp inbound/r04_paging_test.go
func TestR04_PagedBacklogAfterRestart(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "inbound", "R-4-paging", harness.Options{
		Guarantees: []string{"R-4", "R-3", "R-6"},
		Title:      "a prompt reachable only via @odata.nextLink after downtime is answered once",
		Budget:     90 * time.Second,
		// Several pages can be read per poll until the cursor reaches the live edge.
		Interval: 500 * time.Millisecond,
		Graph:    fakegraph.Options{MessagePageLimit: 30},
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r04-paging")

	s.StopSUT()
	older, newer := s.Token("pageone"), s.Token("pagetwo")
	post(s, work.ID, "Older request "+older)
	const interveningEvents = 30
	for range interveningEvents {
		_, err := s.Graph.PostSystemEvent(work.ID)
		testOK(t, err)
	}
	post(s, work.ID, "Newer request "+newer)
	restartSeq := s.Graph.LastSeq()
	for _, token := range [...]string{older, newer} {
		enqueue(s, fakemodel.Text(answerFor(token)))
	}
	s.StartSUT()
	for i, token := range [...]string{older, newer} {
		prompt := modelPrompt(s, modelRequest(s, i+1))
		s.Check("R-4 Pi receives the paged request in order", strings.Contains(prompt, token), token, clip(prompt, 160))
		awaitMessage(s, work.ID, answerFor(token))
		awaitMessage(s, control.ID, token)
	}
	assertAnswerOrder(s, work.ID, []string{older, newer})

	reads := s.Graph.Requests(fakegraph.RequestFilter{Route: "GET /chats/{chat}/messages", ChatID: work.ID, Since: restartSeq})
	paged := 0
	for _, r := range reads {
		if strings.Contains(r.Query, "skiptoken") {
			paged++
		}
	}
	s.Check("the work chat nextLink is followed", paged > 0, "at least one nextLink request", fmt.Sprint(paged))
}
