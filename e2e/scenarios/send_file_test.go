package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp chats/send_file_test.go
func TestSendFileCommand(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "SEND-FILE", harness.Options{
		Guarantees: []string{"F-RND-10"},
		Title:      "`helper file <rel-path>` uploads a file from the outbound root; escapes are rejected; usage names the root",
		Budget:     90 * time.Second,
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "send-file")

	usage, okUsage := command(s, work.ID, "helper file", "Outbound root:")
	root := ""
	if i := strings.Index(usage, "Outbound root:"); i >= 0 {
		root = strings.TrimSpace(strings.SplitN(usage[i+len("Outbound root:"):], "\n", 2)[0])
	}
	s.Check("F-RND-10 bare `helper file` shows the usage and the outbound root",
		okUsage && strings.Contains(usage, "helper file <relative-path>") && filepath.IsAbs(root), "usage + absolute root", harness.NormalizeSpace(usage))
	if !filepath.IsAbs(root) {
		return
	}
	checkFileUpload(s, work.ID, root)
}

func checkFileUpload(s *scenario, chat, root string) {
	tok := s.Token("file")
	t := s.T
	if err := os.MkdirAll(filepath.Join(root, "reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "quarterly numbers " + tok + "\n"
	if err := os.WriteFile(filepath.Join(root, "reports", "summary.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(root), "outside-"+tok+".txt")
	if err := os.WriteFile(outside, []byte("secret "+tok), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	_, sent := command(s, chat, "helper file reports/summary.txt", "summary.txt")
	uploaded := s.WaitFor("the file is uploaded and attached", commandLimit, func() (bool, string) {
		return len(s.Graph.OutboundFiles(chat)) > 0, "no attachment yet"
	})
	dots, okDots := command(s, chat, "!file ../outside-"+tok+".txt", "Teams file upload rejected")
	abs, okAbs := command(s, chat, "helper file "+outside, "Teams file upload rejected")
	link, okLink := command(s, chat, "helper file escape.txt", "Teams file upload rejected")
	pollAfter(s, chat)

	files := s.Graph.OutboundFiles(chat)
	got := ""
	if len(files) > 0 {
		got = fmt.Sprintf("%s: %q", files[0].Name, string(files[0].Item.Data))
	}
	s.Check("F-RND-10 the file is sent once through the upload path, with its content",
		sent && uploaded && len(files) == 1 && files[0].Name == "summary.txt" && string(files[0].Item.Data) == content,
		fmt.Sprintf("summary.txt: %q", content), fmt.Sprintf("%d attachments; %s", len(files), got), s.Transcript(chat, 10)...)
	s.Check("F-RND-10 a path with .. is rejected", okDots && strings.Contains(dots, "stay inside the outbound root"), "rejected: must stay inside the outbound root", harness.NormalizeSpace(dots))
	s.Check("F-RND-10 an absolute path is rejected", okAbs && strings.Contains(abs, "must be relative"), "rejected: must be relative", harness.NormalizeSpace(abs))
	s.Check("F-RND-10 a symlink escaping the root is rejected", okLink && strings.Contains(link, "outside the outbound root"), "rejected: outside the outbound root", harness.NormalizeSpace(link))
	for _, f := range s.Graph.DriveItems() {
		if strings.Contains(string(f.Data), "secret "+tok) {
			s.Check("F-RND-10 nothing outside the root is uploaded", false, "no upload of the outside file", f.Name)
		}
	}
}
