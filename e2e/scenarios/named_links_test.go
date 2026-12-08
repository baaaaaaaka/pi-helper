package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp inbound/named_links_test.go
func TestNamedHyperlinksReachPi(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "inbound", "LINKS", harness.Options{
		Title: "named hyperlinks survive Teams admission into Pi input", Budget: 90 * time.Second,
		Golden: harness.GoldenOptions{Skip: "assert the exact named destination and queue prefix removal in model request; existing inbound goldens cover chat rendering"},
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "links")
	for seq, queued := range []bool{false, true} {
		token := s.Token("named-link")
		body := `<p>Continue <a href="https://teams.microsoft.com/l/message/19%3Aexample/123?context=%7B%22contextType%22%3A%22chat%22%7D">移交对话</a> ` + token + `</p>`
		if queued {
			body = strings.Replace(body, "<p>", "<p>helper queue ", 1)
		}
		enqueue(s, fakemodel.Text(answerFor(token)))
		if _, err := s.Graph.PostHTMLAsUser(work.ID, body); err != nil {
			t.Fatal(err)
		}

		prompt := modelPrompt(s, modelRequest(s, seq+1))
		awaitMessage(s, work.ID, answerFor(token))
		good := strings.Contains(prompt, "移交对话: https://teams.microsoft.com/l/message/19%3Aexample/123?context=")
		if queued {
			good = good && !strings.Contains(prompt, "helper queue")
		}
		s.Check("Pi sees the named destination", good, "one call containing the label and URL, without the queue command", fmt.Sprintf("expected input=%t", good))
	}
}
