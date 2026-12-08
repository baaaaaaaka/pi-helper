package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp dashboard/cli_chat_test.go
func TestSendFileCLI(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "SEND-FILE-CLI", harness.Options{
		Guarantees: []string{"F-RND-10"},
		Title:      "`cxp teams send-file`: a file from the outbound root, or a local path with --allow-local-path, sent to s001; refusals; kept while no helper runs",
		Budget:     5 * time.Minute,
	})
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "cli-file")
	usage, ok := command(s, work.ID, "helper file", "Outbound root:")
	_, root, _ := strings.Cut(usage, "Outbound root:")
	root = strings.TrimSpace(strings.SplitN(root, "\n", 2)[0])
	if !ok || !filepath.IsAbs(root) {
		t.Fatalf("no absolute outbound root in reply: %q", usage)
	}
	token := s.Token("file")
	const rel = "reports/notes.txt"
	content := "release notes " + token + "\n"
	localContent := "local file " + token + "\n"
	testOK(t, os.MkdirAll(filepath.Join(root, "reports"), 0o755))
	testOK(t, os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644))
	local := filepath.Join(s.Env.WorkDir(t, "elsewhere"), "local.txt")
	testOK(t, os.WriteFile(local, []byte(localContent), 0o644))
	sendFileCLIRefusals(s, work.ID, rel, local)
	out, code := s.RunCLI(commandLimit, "teams", "send-file", rel, "--session", "s001")
	s.Check("a file is sent to s001", code == 0 && strings.Contains(out, "Sent Teams file attachment: notes.txt") &&
		strings.Contains(out, "Target session: s001"), "sent to s001", fmt.Sprintf("exit %d: %s", code, out))

	out, code = s.RunCLI(commandLimit, "teams", "send-file", local, "--allow-local-path", "--chat-id", work.ID, "--yes", "--message", "Local notes "+token)
	s.Check("the explicit local path is accepted", code == 0 && strings.Contains(out, "Sent Teams file attachment: local.txt"),
		"sent local.txt", fmt.Sprintf("exit %d: %s", code, out))
	files := s.Graph.OutboundFiles(work.ID)
	s.Check("both files have their original bytes", len(files) == 2 && files[0].Name == "notes.txt" &&
		string(files[0].Item.Data) == content && files[1].Name == "local.txt" && string(files[1].Item.Data) == localContent,
		"notes.txt and local.txt with their original content", fmt.Sprintf("%d files", len(files)))
	checkSendFileCLIOrder(s, work.ID, token)
	checkSendFileCLIRecovery(s, work.ID, rel)
}

func sendFileCLIRefusals(s *scenario, chat, rel, local string) {
	for _, c := range [...]struct {
		args []string
		want string
	}{
		{[]string{rel}, "choose a target with --session or --chat-id"},
		{[]string{rel, "--chat-id", chat}, "refusing explicit --chat-id without --yes"},
		{[]string{local, "--session", "s001"}, "absolute paths require --allow-local-path"},
		{[]string{"../outside.txt", "--session", "s001"}, "path must stay under Teams outbound root"},
		{[]string{rel, "--session", "s999"}, "Teams session not found: s999"},
	} {
		recreateRefused(s, c.want, append([]string{"teams", "send-file"}, c.args...)...)
	}
	n := len(s.Graph.OutboundFiles(chat))
	s.Check("no refused command uploads a file", n == 0, "0 files", fmt.Sprint(n))
}

func checkSendFileCLIOrder(s *scenario, chat, token string) {
	const cli = "pih-cli"
	var note, file int64
	for _, m := range s.SUTMessages(chat) {
		if strings.Contains(m.PlainText(), "Local notes "+token) {
			note = m.RequestSeq
		}
		if strings.Contains(m.PlainText(), "📎 local.txt") {
			file = m.RequestSeq
		}
	}
	s.Check("the optional note precedes the file", note > 0 && file > note, "note before file", fmt.Sprintf("note %d, file %d", note, file))
	graph := s.Graph.Requests(fakegraph.RequestFilter{Instance: cli})
	s.Check("the CLI uses the helper mailbox", len(graph) == 0, "no direct Graph requests", fmt.Sprint(len(graph)))
}

func checkSendFileCLIRecovery(s *scenario, chat, rel string) {
	s.StopSUT()
	out, code := s.RunCLI(commandLimit, "teams", "send-file", rel, "--session", "s001")
	n := len(s.Graph.OutboundFiles(chat))
	s.Check("the stopped helper keeps the request without dispatching it", code == 0 && n == 2 &&
		strings.Contains(out, "The request is kept and runs when the helper starts"),
		"request kept, still 2 files", fmt.Sprintf("exit %d; %d files: %s", code, n, out))
	once := s.NewPeer("once", harness.PeerOptions{Args: []string{"--once"}})
	testOK(s.T, once.Start(s.Ctx()))
	exited := s.Poll(commandLimit, func() bool { return !once.Running() })
	n = len(s.Graph.OutboundFiles(chat))
	s.Check("run --once sends the pending file then exits", exited && once.ExitErr() == nil && n == 3,
		"exit 0, 3 files", fmt.Sprintf("exited=%v err=%v files=%d", exited, once.ExitErr(), n))
}
