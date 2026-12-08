package scenarios

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp edits/edits_test.go
func TestUserLabel(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "edits", "EDIT-LABEL", harness.Options{
		Guarantees: []string{"F-RND-4", "R-8", "UX:附录A/输入", "UX:附录A/消息"},
		Title:      "owner messages retain their content and receive label and initial receipt in one edit",
		Budget:     120 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	from := s.Graph.LastSeq()
	status := post(s, control.ID, "status")
	checkLabel(s, status, "status")

	work, _ := newWorkChat(s, control, "label")
	token := s.Token("prompt")
	enqueue(s, fakemodel.Text(answerFor(token)))
	prompt := post(s, work.ID, "Please answer "+token)
	awaitMessage(s, work.ID, answerFor(token))
	awaitMessage(s, control.ID, token)
	checkLabel(s, prompt, "Please answer")
	cmd := post(s, work.ID, "helper status")
	checkLabel(s, cmd, "helper status")
	checkAttachmentLabels(s, control.ID, work.ID)
	checkLabelEdits(s, from, control.ID, work.ID)
}

func checkAttachmentLabels(s *scenario, control, work string) {
	s.T.Helper()
	token := s.Token("file")
	enqueue(s, fakemodel.Text(answerFor(token)))
	file, err := s.Graph.PostFileAsUser(work, "Read the attached notes "+token, "notes.txt", []byte("notes"))
	testOK(s.T, err)
	awaitMessage(s, work, answerFor(token))
	awaitMessage(s, control, token)
	f := checkLabel(s, file, "Read the attached notes")
	s.Check("file survives the label", len(f.Attachments) == len(file.Attachments) && strings.Contains(f.Content, "<attachment"),
		"original attachment and placeholder", clip(f.Content, 200))

	const tinyPNG = "89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c4890000000d49444154789c63000100000500010d0a2db40000000049454e44ae426082"
	png, err := hex.DecodeString(tinyPNG)
	testOK(s.T, err)
	token = s.Token("image")
	enqueue(s, fakemodel.Text(answerFor(token)))
	image, err := s.Graph.PostImageAsUser(work, "Describe this image "+token, png)
	testOK(s.T, err)
	awaitMessage(s, work, answerFor(token))
	awaitMessage(s, control, token)
	got := checkLabel(s, image, "Describe this image")
	s.Check("pasted image retains the hosted bytes and receipt", got.Hosted == image.Hosted && strings.Contains(got.Content, "Received at"),
		"hosted image and receipt kept", clip(got.Content, 200))
}

func checkLabel(s *scenario, original fakegraph.Message, text string) fakegraph.Message {
	s.T.Helper()
	const label = "🧑‍💻 User:"
	var got fakegraph.Message
	s.Require("the owner message is labelled: "+text, commandLimit, func() (bool, string) {
		for _, msg := range s.Graph.Messages(original.ChatID) {
			if msg.ID == original.ID && strings.HasPrefix(harness.NormalizeSpace(msg.PlainText()), label) {
				got = msg
				return true, ""
			}
		}
		return false, "waiting for edit"
	})
	plain := harness.NormalizeSpace(got.PlainText())
	s.Check("owner message keeps its text under one label", strings.Contains(plain, text) && strings.Count(plain, label) == 1, text, clip(plain, 160))
	return got
}

func checkLabelEdits(s *scenario, from int64, chats ...string) {
	s.T.Helper()
	edits := map[string]int{}
	for _, chat := range chats {
		for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Route: "PATCH /chats/{chat}/messages/{message}", ChatID: chat, Since: from}) {
			edits[r.Path]++
		}
		for _, m := range s.SUTMessages(chat) {
			if m.PatchCount > 0 && strings.HasPrefix(harness.NormalizeSpace(m.PlainText()), "🧑‍💻 User:") {
				s.Check("helper posts remain unlabelled", false, "0 labelled posts", clip(m.Content, 160))
			}
		}
	}
	once := 0
	for _, n := range edits {
		if n == 1 {
			once++
		}
	}
	s.Check("each ordinary message gets exactly one combined edit", len(edits) == 6 && once == 6, "6 messages with one edit each", fmt.Sprint(edits))
}
