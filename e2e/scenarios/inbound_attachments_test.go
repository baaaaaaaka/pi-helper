package scenarios

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp chats/r37_attachments_test.go
func TestR37_InboundAttachmentsReachCodex(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "R-37", harness.Options{
		Guarantees: []string{"R-37", "R-3"},
		Title:      "pasted image and attached file reach Codex byte-identical, with the original file name",
		Budget:     90 * time.Second,
	})
	modelCount(s, 2)
	png := tinyPNG()
	doc := bytes.Repeat([]byte("e2e attachment line\n"), 300)
	imgTok, fileTok := s.Token("image"), s.Token("file")

	control := readyControlChat(s)
	work, cwd := newWorkChat(s, control, "r37")
	enqueue(s, fakemodel.Text(answerFor(imgTok)))
	if _, err := s.Graph.PostImageAsUser(work.ID, "What is in this picture? "+imgTok, png); err != nil {
		t.Fatal(err)
	}
	awaitMessage(s, work.ID, answerFor(imgTok))
	awaitMessage(s, control.ID, imgTok)
	fileGate := fakemodel.NewBarrier()
	enqueue(s, fileGate, fakemodel.Text(answerFor(fileTok)))
	if _, err := s.Graph.PostFileAsUser(work.ID, "Please review the attached notes "+fileTok, "design notes.txt", doc); err != nil {
		t.Fatal(err)
	}
	awaitBarrier(s, fileGate)
	checkModelPrompt(s, 1, imgTok)
	checkModelPrompt(s, 2, fileTok)
	checkInboundAttachmentBytes(s, cwd, png, doc)
	fileGate.Release()
	awaitMessage(s, work.ID, answerFor(fileTok))
	awaitMessage(s, control.ID, fileTok)
	var fetches []string
	for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Method: "GET"}) {
		if strings.Contains(r.Route, "hostedContents") || strings.Contains(r.Route, "/shares/") {
			fetches = append(fetches, fmt.Sprintf("%s -> %d", r.Route, r.Status))
		}
	}
	s.Note("attachment fetches: %v", fetches)
}

func tinyPNG() []byte {
	return []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0xf8, 0xcf, 0xc0, 0xf0,
		0x1f, 0x00, 0x05, 0x00, 0x01, 0xff, 0x89, 0x99, 0x3d, 0x1d, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45,
		0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
}
func checkInboundAttachmentBytes(s *scenario, cwd string, png, doc []byte) {
	images := requestImages(s, modelRequest(s, 1))
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	s.Check("pasted image reaches Pi byte-identical", len(images) == 1 && images[0] == want,
		"one PNG with original bytes", fmt.Sprintf("%d images", len(images)))
	prompt := modelPrompt(s, modelRequest(s, 2))
	fileRE := regexp.MustCompile(`(?m)^- (\S.*?) \(original name: design notes\.txt; [^()]*\)$`)
	match := fileRE.FindStringSubmatch(prompt)
	if len(match) != 2 {
		s.T.Errorf("missing original file in model prompt: %s", clip(prompt, 400))
		return
	}
	path := match[1]
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	data, err := readDocument(path)
	testOK(s.T, err)
	s.Check("attached file reaches Pi with its name and bytes", data == string(doc),
		"design notes.txt with original bytes", fmt.Sprintf("%d bytes", len(data)))
}

func requestImages(s *scenario, req fakemodel.Request) []string {
	s.T.Helper()
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	testOK(s.T, json.Unmarshal([]byte(req.Body), &body))
	for i := len(body.Messages) - 1; i >= 0; i-- {
		msg := body.Messages[i]
		if msg.Role == "user" {
			return contentImages(s, msg.Content)
		}
	}
	return nil
}

func contentImages(s *scenario, data []byte) []string {
	if len(data) == 0 || data[0] != '[' {
		return nil
	}
	var blocks []struct {
		Type  string
		Image struct{ URL string } `json:"image_url"`
	}
	testOK(s.T, json.Unmarshal(data, &blocks))
	var images []string
	for _, block := range blocks {
		if block.Type == "image_url" {
			images = append(images, block.Image.URL)
		}
	}
	return images
}
