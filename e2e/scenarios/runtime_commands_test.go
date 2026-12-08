package scenarios

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/update/self"
)

// cxp entry/run_once_test.go
func TestRunInterval(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "RUN-INTERVAL", harness.Options{
		Guarantees: []string{"F-CLI-3"}, Budget: 120 * time.Second,
		Title: "`cxp teams run --interval 3s`: the control chat is read every 3 s instead of the default pace, and the helper still answers",
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "interval")
	base := observedReadSpan(s, control.ID, s.SUT)
	s.StopSUT()
	slow := s.NewPeer("slow", harness.PeerOptions{Args: []string{"--interval", "3s"}})
	testOK(t, slow.Start(s.Ctx()))
	s.Require("the --interval helper serves", commandLimit, func() (bool, string) {
		return servesTeams(slow) || !slow.Running(), clipTail(slow.Output(), 450)
	})
	if !s.Check("the entry point accepts --interval", slow.Running() && servesTeams(slow), "serving", clipTail(slow.Output(), 450)) {
		return
	}
	paced := observedReadSpan(s, control.ID, slow)
	s.Check("three slow polls span at least three times the default span", base > 0 && paced >= 3*base, "slow ≥ 3× default", fmt.Sprint(paced, "/", base))
	token := s.Token("paced")
	prompt := "With a slow pace " + token
	answerByPeer(s, slow, work.ID, prompt, token)
	awaitMessage(s, control.ID, token)
	expectWorkTopic(s, work.ID, prompt)
}

func observedReadSpan(s *scenario, chat string, p harness.SUT) time.Duration {
	s.T.Helper()
	const samples = 4
	from := s.Graph.LastSeq()
	var reads []fakegraph.Request
	s.Require("control poll samples from "+p.Name(), commandLimit, func() (bool, string) {
		reads = s.Graph.Requests(fakegraph.RequestFilter{Since: from, ChatID: chat, Method: "GET", Instance: p.Instance(), Route: "GET /chats/{chat}/messages"})
		return len(reads) >= samples, fmt.Sprint(len(reads))
	})
	return reads[samples-1].At.Sub(reads[0].At)
}

// cxp entry/status_versions_test.go
func TestStatusRunningInstalledAndLastPoll(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "STATUS-VERSIONS", harness.Options{
		Guarantees: []string{"F-CLI-1", "R-17"}, Budget: 120 * time.Second,
		Title: "`cxp teams status`: running vs installed version (a newer install shown as pending until the restart) and the last poll",
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "status")
	token := s.Token("status")
	answerPrompt(s, work.ID, "Status task "+token, token)
	awaitMessage(s, control.ID, token)
	expectWorkTopic(s, work.ID, "Status task "+token)
	pollAfter(s, control.ID)
	path := filepath.Join(filepath.Dir(s.Env.Vars["PIH_CONFIG"]), "runtime")
	runtimes := self.Store{Root: path}
	const newer = "v9.9.9-e2e"
	res := statusResult(s)
	out, code := res.Stdout, res.Code
	running := statusLine(out, "Running version:")
	s.Check("the initial status reports the same installed and running versions", code == 0 && running != "" &&
		strings.TrimPrefix(running, "Running version:") == strings.TrimPrefix(statusLine(out, "Installed version:"), "Installed version:") &&
		statusLine(out, "Pending version:") == "", "equal versions, no pending", out)
	lastPoll := regexp.MustCompile(`^Last poll: \S+ \(\d{1,2}s ago\)$`)
	s.Check("status shows a recent poll", lastPoll.MatchString(statusLine(out, "Last poll:")), "Last poll: <time> (<100s ago)", out)
	_, err := runtimes.Install(s.Ctx(), s.Opts.Binary, newer, verifyRuntimeFile)
	testOK(t, err)
	res = statusResult(s)
	out, code = res.Stdout, res.Code
	pending := "Pending version: " + newer + " installed, not running yet (the running helper switches to it when it restarts)"
	s.Check("installed version is pending and the running one is unchanged", code == 0 && statusLine(out, "Running version:") == running &&
		statusLine(out, "Pending version:") == pending && statusLine(out, "Installed version:") == "Installed version: "+newer, pending, out)
	s.StopSUT()
	res = statusResult(s)
	out, code = res.Stdout, res.Code
	s.Check("after stop, status has only the stopped helper's last poll", code == 0 && statusLine(out, "Pending version:") == "" &&
		strings.Contains(statusLine(out, "Last poll:"), "not running"), "last poll retained, no pending", out)
}

func statusResult(s *scenario) harness.CLIResult {
	return s.RunCLIAs(commandLimit, harness.CLIAs{Poll: true}, "teams", "status")
}

func verifyRuntimeFile(_ context.Context, target self.Runtime) error {
	info, err := os.Stat(target.Path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0 {
		return fmt.Errorf("runtime is not executable: %s", target.Path)
	}
	return nil
}

// cxp faults/setup_error_test.go
func TestSetupErrorNoticeAndRetry(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "faults", "SETUP-ERR", harness.Options{
		Guarantees: []string{"F-TRN-16", "F-TRN-4"}, Budget: 120 * time.Second, NoStart: true,
		Title: "Codex cannot start (Node.js missing): one setup notice, no automatic retry; `helper retry last` runs it once fixed",
	})
	modelCount(s, 1)
	const diagnostic = "/usr/bin/env: 'node': No such file or directory"
	module := filepath.Join(s.Env.Root, "pi-setup.mjs")
	flag := filepath.Join(s.Env.Root, "node-missing")
	entry := s.Opts.UserEnv["PIH_PI_ENTRY"]
	program := fmt.Sprintf("import {existsSync} from 'node:fs';\nif (existsSync(%q)) throw new Error(%q);\nexport * from %q;\n", flag, diagnostic, entry)
	testOK(t, os.WriteFile(module, []byte(program), 0o600))
	s.Opts.UserEnv["PIH_PI_ENTRY"] = module
	s.StartSUT()
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "setup-err")
	testOK(t, os.WriteFile(flag, nil, 0o600))
	token := s.Token("setup")
	post(s, work.ID, "Build the report "+token)
	notice := awaitReply(s, work.ID, "could not find its Node.js runtime")
	s.Check("a single setup notice names the diagnostic, safe retry and outcome", strings.Contains(notice, diagnostic) &&
		strings.Contains(notice, "No user work ran or was duplicated") && strings.Contains(notice, "helper retry last") &&
		countIn(s, work.ID, "could not find its Node.js runtime") == 1, "one complete setup warning", notice)
	s.Check("the failed launch does not call the model or leak fixture paths", countPrompts(s, token) == 0 &&
		!strings.Contains(notice, s.Env.Root), "0 model calls, no private paths", notice)
	testOK(t, os.Remove(flag))
	retryToken(s, work.ID, token)
}

func retryToken(s *scenario, chat, token string) {
	s.T.Helper()
	enqueue(s, fakemodel.Text(answerFor(token)))
	expectCommand(s, chat, "helper retry last", "again as")
	awaitMessage(s, chat, answerFor(token))
	s.Check("explicit retry runs the original request once", countPrompts(s, token) == 1, "1", fmt.Sprint(countPrompts(s, token)))
	assertSingleFinal(s, chat, token)
}
