package scenarios

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
)

// cxp chats/prompt_input_test.go
func TestMemoryCitationsHidden(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "F-MIR-8", harness.Options{
		Guarantees: []string{"F-MIR-8", "R-23"},
		Title:      "<oai-mem-citation> blocks are stripped from answers, progress and mirrored TUI records; the visible text is delivered",
		Budget:     120 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "cite")
	tok := s.Token("cite")
	canaries := [...]string{s.Token("CANARYANSWER"), s.Token("CANARYPROGRESS"), s.Token("CANARYTUI")}
	const example = "example kept in a code block"
	cite := func(canary string) string {
		return "<oai-mem-citation>\n<citation_entries>\nMEMORY.md:1-3|note=[" + canary +
			"]\n</citation_entries>\n<rollout_ids>\n019d4393-5109-7b10-b5c2-05b2fe8635ba\n</rollout_ids>\n</oai-mem-citation>"
	}
	barrier := fakemodel.NewBarrier()
	defer barrier.Release()
	enqueue(s, fakemodel.Text("Checking the notes from memory "+tok+"\n"+cite(canaries[1])),
		fakemodel.ToolCall{Name: "bash", Arguments: "{\"command\":\"true\"}"})
	enqueue(s, barrier, fakemodel.Text("Visible answer for "+tok+"\n\n```xml\n<oai-mem-citation>"+example+"</oai-mem-citation>\n```\n"+cite(canaries[0])))
	post(s, work.ID, "What did we decide last week "+tok)
	awaitBarrier(s, barrier)
	checkModelPrompt(s, 1, tok)
	awaitMessage(s, work.ID, "Checking the notes from memory "+tok)
	barrier.Release()
	_, answered := s.WaitSUTMessage(work.ID, "Visible answer for "+tok, commandLimit)
	s.Check("visible answer and fenced example are delivered", answered && countIn(s, work.ID, example) == 1,
		"one answer with the example", fmt.Sprint(s.Transcript(work.ID, 12)))
	terminal := attachTerminal(s, onePiSession(s))
	local, prompt := s.Token("tuianswer"), s.Token("tuiprompt")
	enqueue(s, fakemodel.Text("Local answer "+local+"\n"+cite(canaries[2])))
	terminal.input(s, "Continue locally "+prompt+"\r")
	checkModelPrompt(s, 3, prompt)
	terminal.awaitFrame(s, func(frame vtclient.Snapshot) bool {
		return strings.Contains(strings.Join(frame.Lines, "\n"), "Local answer "+local)
	})
	_, mirrored := s.WaitSUTMessage(work.ID, "Local answer "+local, commandLimit)
	s.Check("the local reply is mirrored", mirrored, "local reply in Teams", fmt.Sprint(s.Transcript(work.ID, 12)))
	for _, canary := range append(canaries[:], "citation_entries", "rollout_ids", "019d4393-5109") {
		n := countIn(s, work.ID, canary)
		s.Check("no citation metadata reaches Teams: "+canary, n == 0, "0 messages", fmt.Sprint(n))
	}
}
