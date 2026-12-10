package scenarios

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp chats/prompt_input_test.go
const workChatSafety = "Teams helper safety:\n" +
	"- You are running inside a Pi turn launched by the Teams helper.\n" +
	"- The current Teams request is the `User message` section above. If an earlier task in this conversation is still unfinished, handle the current message first (answer it or apply it as steering), then keep working on that task unless the user cancels it or clearly switches to something else.\n" +
	"- Do not restart, reload, kill, replace, or background the Teams helper process, binary, or service from this turn.\n" +
	"- If an installed helper needs to restart after an update or local repair, finish the answer and tell the user to send `helper restart now` in the Teams control chat.\n" +
	"- If the helper needs a release update, tell the user to send `helper update now`, or `helper update prerelease` only when they asked for prereleases.\n" +
	"- Subagent requests use native Pi subagents. For cross-machine agent delegation, use the pih skill and its `pih delegate` workflow when the task needs another signed-in Teams machine."

const v0120Math = "Put fractions, sums, integrals, matrices, and display math in <m>TeX</m> on a separate line, never in prose, tables, or lists—even if asked for one line. Use backticks for simple inline/literal TeX. Never use $ or \\(...\\). Math markers are not artifacts."

var outboundDirRE = regexp.MustCompile(`write them under this local directory:\n([^\n]+)`)

func workChatEnvelope(user, dir string) string {
	return "User message:\n" + user + "\n\n" + workChatSafety + "\n\n" + v0120Math + "\n\n" +
		"If you need to return generated files or images to the Teams user, write them under this local directory:\n" + dir + "\n\n" +
		"Then include this fenced manifest in your final answer:\n```codex-helper-artifacts\n" +
		`{"version":2,"files":[{"path":"relative/path.ext","name":"display-name.ext"}]}` + "\n```\n\n" +
		"The directory is fixed for this Teams conversation. Use a new relative path for each newly generated file and leave it in place after listing it. Keep your normal answer visible; the helper will upload listed files separately when file-write auth is available."
}

func TestPromptEnvelope(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "F-TRN-14", harness.Options{
		Guarantees: []string{"F-TRN-14", "R-23"},
		Title:      "a Teams prompt reaches Codex with the current envelope: User message section, safety block, math contract, outbound directory and manifest",
		Budget:     60 * time.Second,
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "envelope")
	tok := s.Token("envelope")
	user := "Summarise the build log  \nand list the failing tests " + tok
	answerPrompt(s, work.ID, user, tok)
	awaitMessage(s, control.ID, tok)
	prompt := modelPrompt(s, modelRequest(s, 1))
	dir := ""
	if m := outboundDirRE.FindStringSubmatch(prompt); m != nil {
		dir = m[1]
	}
	want := workChatEnvelope("Summarise the build log\nand list the failing tests "+tok, dir)
	s.Check("F-TRN-14 the prompt matches the expected envelope byte for byte", dir != "" && prompt == want,
		"User message + safety + math + outbound directory + manifest instructions", firstDiff(prompt, want))
	s.Check("F-TRN-14 the outbound directory is a directory of this helper", strings.HasPrefix(dir, s.Env.Root+"/"), "under the scenario root", dir)
	var leaked []string
	for _, m := range s.SUTMessages(work.ID) {
		for _, w := range []string{"User message:", "Teams helper safety", "codex-helper-artifacts", "write them under this local directory"} {
			if strings.Contains(m.PlainText(), w) {
				leaked = append(leaked, w)
			}
		}
	}
	s.Check("R-23 no part of the envelope is posted", len(leaked) == 0, "none", fmt.Sprint(leaked), s.Transcript(work.ID, 8)...)
}

func firstDiff(got, want string) string {
	if got == want {
		return "identical"
	}
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	return fmt.Sprintf("differs at byte %d: got %q, want %q", i, clip(got[i:], 160), clip(want[i:], 160))
}
