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

// cxp chats/prompt_input_test.go
func TestAttachmentLimits(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "F-RND-8", harness.Options{
		Guarantees: []string{"F-RND-8", "R-37"},
		Title:      "media and file limits reject overflow; twenty references run in source order",
		Budget:     120 * time.Second,
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "limits")
	cases := []struct {
		name   string
		images int
		files  int
		quotes int
		want   string
	}{
		{"6 images", 6, 0, 0, "Teams message has more than 5 inline Teams media attachments. Please send fewer media items in one message."},
		{"6 files", 0, 6, 0, "Teams message has more than 5 file attachments. Please send fewer files in one message."},
	}
	for _, c := range cases {
		tok := s.Token("over")
		from := s.Graph.LastSeq()
		if _, err := s.Graph.PostAttachmentsAsUser(work.ID, c.name+" "+tok, attachmentImages(c.images), attachmentFiles(c.files), attachmentQuotes(c.quotes)...); err != nil {
			t.Fatal(err)
		}
		_, refused := s.WaitSUTMessage(work.ID, c.want, commandLimit)
		pollAfter(s, work.ID)
		var replies []string
		for _, m := range s.SUTMessages(work.ID) {
			if m.RequestSeq > from {
				replies = append(replies, harness.NormalizeSpace(m.PlainText()))
			}
		}
		s.Check("F-RND-8 "+c.name+": refused with v0.1.20's text and nothing else", refused && len(replies) == 1 && strings.Contains(replies[0], c.want),
			"1 reply: "+c.want, fmt.Sprintf("%q", replies))
		s.Check("F-RND-8 "+c.name+": no Pi turn", countPrompts(s, tok) == 0, "0 turns", fmt.Sprint(countPrompts(s, tok)))
	}
	at := s.Token("atlimit")
	enqueue(s, fakemodel.Text(answerFor(at)))
	if _, err := s.Graph.PostAttachmentsAsUser(work.ID, "Everything at the limit "+at, attachmentImages(5), attachmentFiles(5), attachmentQuotes(20)...); err != nil {
		t.Fatal(err)
	}
	_, answered := s.WaitSUTMessage(work.ID, answerFor(at), commandLimit)
	checkAttachmentLimitRequest(s, work.ID, at, answered)
}

func attachmentImages(n int) [][]byte {
	png := tinyPNG()
	out := make([][]byte, n)
	for i := range out {
		out[i] = append(append([]byte(nil), png...), byte(i)) // distinct bytes per image
	}
	return out
}
func attachmentFiles(n int) []fakegraph.FileSpec {
	out := make([]fakegraph.FileSpec, n)
	for i := range out {
		out[i] = fakegraph.FileSpec{Name: fmt.Sprintf("notes-%d.txt", i+1), Data: []byte(fmt.Sprintf("file %d\n", i+1))}
	}
	return out
}
func attachmentQuotes(n int) []fakegraph.QuoteSpec {
	out := make([]fakegraph.QuoteSpec, n)
	for i := range out {
		out[i] = fakegraph.QuoteSpec{MessageID: fmt.Sprintf("170000000%04d", i), Preview: fmt.Sprintf("quoted %d", i+1), SenderName: "E2E Owner"}
	}
	return out
}

func checkAttachmentLimitRequest(s *scenario, chat, token string, answered bool) {
	req := modelRequest(s, 1)
	prompt := modelPrompt(s, req)
	images5 := len(requestImages(s, req)) == 5
	files5 := strings.Count(prompt, "\n- ") >= 10 && strings.Contains(prompt, "(original name: notes-5.txt; text/plain)")
	var refs []string
	for n := 1; n <= 20; n++ {
		refs = append(refs, fmt.Sprintf("\n%d. From: E2E Owner; Source: Teams reference preview\n   quoted %d\n", n, n))
	}
	s.Check("F-RND-8 5 images, 5 files and 20 quotes run in one request",
		answered && images5 && files5 && inOrder(prompt, refs...) && strings.Contains(prompt, token),
		"five image inputs, five files, twenty ordered quotes", clip(prompt, 400), s.Transcript(chat, 12)...)
}
