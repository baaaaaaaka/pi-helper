package scenarios

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp entry/cli_readonly_test.go
func TestDiagnosticsAreReadOnly(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "CLI-READONLY", harness.Options{
		Guarantees: []string{"F-SET-4", "F-CLI-2", "R-46"},
		Title:      "`teams setup`, `status`, `doctor` and `doctor --live` send nothing, write nothing and never block the running helper",
		Budget:     120 * time.Second,
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "readonly")
	tok := s.Token("before")
	answerPrompt(s, work.ID, "Something to store "+tok, tok)
	awaitMessage(s, control.ID, tok)

	waitDiagnosticControl(s, control.ID)
	checkLiveDiagnostics(s, control.ID)
	tok2 := s.Token("during")
	// Stop after Graph accepts the answer and before the helper can send a completion alert.
	hold := s.Graph.AddFault(fakegraph.Fault{Name: "hold final receipt", Method: "POST",
		ChatID: work.ID, Kind: fakegraph.FaultAcceptedHold, Times: 1, Match: answerPostMatcher(answerFor(tok2))})
	answerPrompt(s, work.ID, "Still answering? "+tok2, tok2)
	s.Check("Graph accepted the second answer", hold.Fired() == 1, "one accepted answer", fmt.Sprint(hold.Fired()))
	checkStoppedDiagnostics(s)
}

func waitDiagnosticControl(s *scenario, chat string) {
	s.T.Helper()
	// The control chat exists before the daemon publishes its status snapshot.
	s.Require("the daemon publishes the control chat in its status", commandLimit, func() (bool, string) {
		res := s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, "teams", "control")
		decoded, err := url.PathUnescape(res.Stdout)
		return res.Code == 0 && err == nil && strings.Contains(decoded, "/chat/"+chat+"/"), res.Combined
	})
}

func checkLiveDiagnostics(s *scenario, control string) {
	cliRequests := func(since int64) []fakegraph.Request {
		var out []fakegraph.Request
		for _, r := range s.Graph.Requests(fakegraph.RequestFilter{Since: since}) {
			if strings.HasPrefix(r.Instance, "pih-cli") {
				out = append(out, r)
			}
		}
		return out
	}
	describe := func(rs []fakegraph.Request) string {
		var parts []string
		for _, r := range rs {
			parts = append(parts, r.Method+" "+r.Route)
		}
		return fmt.Sprint(parts)
	}
	run := func(args ...string) harness.CLIResult {
		// Their output names paths and times: not part of the golden.
		return s.RunCLIAs(30*time.Second, harness.CLIAs{Poll: true}, args...)
	}

	// While the helper runs.
	for _, args := range [][]string{{"teams", "setup"}, {"teams", "status"}, {"teams", "doctor"}} {
		from := s.Graph.LastSeq()
		res := run(args...)
		rs := cliRequests(from)
		s.Check(fmt.Sprintf("`pih %s` succeeds and sends no Graph request", strings.Join(args, " ")), res.Code == 0 && len(rs) == 0,
			"exit 0, no request", fmt.Sprintf("exit %d, %s: %.200q", res.Code, describe(rs), res.Combined))
	}
	from := s.Graph.LastSeq()
	res := run("teams", "doctor", "--live")
	rs := cliRequests(from)
	var writes []string
	reads := map[string]bool{}
	for _, r := range rs {
		if r.Host == "graph.microsoft.com" {
			if r.Method != "GET" {
				writes = append(writes, r.Method+" "+r.Route)
			} else if r.Route == "GET /me" || r.ChatID == control {
				reads[r.Route] = true
			}
		}
	}
	s.Check("`pih teams doctor --live` reads the account and the control chat", res.Code == 0 && reads["GET /me"] && reads["GET /chats/{chat}/messages"],
		"exit 0; GET /me and GET /chats/{chat}/messages", fmt.Sprintf("exit %d, %s: %.200q", res.Code, describe(rs), res.Combined))
	s.Check("`pih teams doctor --live` writes nothing to Teams", len(writes) == 0, "no Graph write", fmt.Sprint(writes))
}

func checkStoppedDiagnostics(s *scenario) {
	t := s.T
	// With the helper stopped.
	s.StopSUT()
	before := treeHashes(t, s.Env.StateDir)
	for _, args := range [][]string{{"teams", "status"}, {"teams", "doctor"}, {"teams", "doctor", "--live"}} {
		res := s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, args...)
		after := treeHashes(t, s.Env.StateDir)
		diff := hashDiff(before, after)
		s.Check(fmt.Sprintf("`pih %s` on a stopped helper changes nothing under the state directory", strings.Join(args, " ")),
			res.Code == 0 && len(diff) == 0, "exit 0, no file changed or created", fmt.Sprintf("exit %d, %v", res.Code, diff))
		before = after
	}
}

func treeHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[path] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	})
	testOK(t, err)
	return out
}

func hashDiff(a, b map[string]string) []string {
	var diff []string
	for p, h := range b {
		switch old, ok := a[p]; {
		case !ok:
			diff = append(diff, "created "+filepath.Base(p))
		case old != h:
			diff = append(diff, "changed "+filepath.Base(p))
		}
	}
	for p := range a {
		if _, ok := b[p]; !ok {
			diff = append(diff, "removed "+filepath.Base(p))
		}
	}
	sort.Strings(diff)
	return diff
}
