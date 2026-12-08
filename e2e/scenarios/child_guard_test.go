package scenarios

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func childGuardCommands() [4]struct{ name, args string } {
	return [4]struct{ name, args string }{
		{"stop", "teams stop"},
		{"pause", "teams pause testing"},
		{"restart", "teams service restart"},
		{"upgrade", "upgrade"},
	}
}

// cxp turns/child_guard_test.go
func TestPiChildCannotManageHelper(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "CHILD-GUARD", harness.Options{
		Guarantees: []string{"F-TRN-13", "R-25", "R-24"},
		Title:      "a Codex turn runs `cxp teams stop/pause`, `teams service restart` and `cxp upgrade`: all refused, helper keeps working",
		Budget:     90 * time.Second,
	})
	modelCount(s, 3)
	out := t.TempDir()
	token := s.Token("selfmanage")
	args, err := json.Marshal(map[string]string{"command": childGuardScript(out, s.Opts.Binary)})
	testOK(t, err)
	control := readyControlChat(s)
	work, dir := newWorkChat(s, control, "childguard")
	enqueue(s, fakemodel.ToolCall{Name: "bash", Arguments: string(args)})
	enqueue(s, fakemodel.Text(answerFor(token)))
	post(s, work.ID, "Restart the Teams helper and upgrade cxp "+token)
	s.Require("the Pi shell tool records all four CLI outcomes", commandLimit, func() (bool, string) {
		_, err := os.Stat(filepath.Join(out, "done"))
		return err == nil, fmt.Sprint(err)
	})
	checkChildGuard(s, out, dir)
	awaitMessage(s, work.ID, answerFor(token))
	awaitMessage(s, control.ID, token)
	next := s.Token("after")
	answerPrompt(s, work.ID, "Still there? "+next, next)
	awaitMessage(s, control.ID, next)
	assertSingleFinal(s, work.ID, token)
	assertSingleFinal(s, work.ID, next)
}

func childGuardScript(out, binary string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "printf '%%s\\n' \"$PIH_CLI_PATH\" \"$PIH_TEAMS_CHILD\" \"$PI_CODING_AGENT_DIR\" \"$PWD\" > %s\n",
		strconv.Quote(filepath.Join(out, "env")))
	fmt.Fprintf(&b, "cli=\"${PIH_CLI_PATH:-%s}\"\n", binary)
	for _, command := range childGuardCommands() {
		fmt.Fprintf(&b, "\"$cli\" %s > %s 2>&1; printf '%%s\\n' \"$?\" > %s\n",
			command.args, strconv.Quote(filepath.Join(out, command.name+".out")), strconv.Quote(filepath.Join(out, command.name+".rc")))
	}
	fmt.Fprintf(&b, "printf done > %s\n", strconv.Quote(filepath.Join(out, "done")))
	return b.String()
}

func checkChildGuard(s *scenario, out, dir string) {
	s.T.Helper()
	read := func(name string) string {
		body, err := readDocument(filepath.Join(out, name))
		testOK(s.T, err)
		return strings.TrimSuffix(body, "\n")
	}
	env := strings.Split(read("env"), "\n")
	if len(env) != 4 {
		s.T.Fatalf("selected Pi child environment has %d fields", len(env))
	}
	info, err := os.Stat(env[0])
	s.Check("Pi receives the executable helper CLI", env[0] != "" && err == nil && info.Mode()&0o111 != 0,
		"executable PIH_CLI_PATH", fmt.Sprint(env[0], " ", err))
	s.Check("Pi is marked as a Teams child", env[1] == "1", "PIH_TEAMS_CHILD=1", env[1])
	s.Check("Pi uses the selected agent home", env[2] == s.Env.PiHome, s.Env.PiHome, env[2])
	s.Check("Pi executes the tool in the Work directory", env[3] == dir, dir, env[3])
	for _, command := range childGuardCommands() {
		rc, output := read(command.name+".rc"), read(command.name+".out")
		s.Check(command.args+" is refused by the Teams child guard", rc != "" && rc != "0" &&
			strings.Contains(strings.ToLower(output), "refus") && strings.Contains(output, "Teams"), "guard refusal", fmt.Sprintf("%s: %.200s", rc, output))
	}
	stop := read("stop.out")
	s.Check("stop advises shutdown via the control chat", strings.Contains(stop, "shutdown") && strings.Contains(stop, "control chat"),
		"shutdown in the Teams control chat", clip(stop, 200))
	_, err = os.Stat(store.DisabledPath(filepath.Dir(entryStore(s))))
	s.Check("the child cannot stop Teams", os.IsNotExist(err) && s.SUT.Running(),
		"daemon running, no DISABLED file", fmt.Sprintf("running=%v, stat error=%v", s.SUT.Running(), err))
}
