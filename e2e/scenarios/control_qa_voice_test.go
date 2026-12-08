package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp commands/control_qa_test.go
func TestControlVoiceQuestion(t *testing.T) {
	harness.Parallel(t)
	script := filepath.Join(t.TempDir(), "asr.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'transcribed: %s\\n' \"$(cat \"$1\")\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := newScenario(t, "commands", "CTL-QA-VOICE", harness.Options{
		Guarantees: []string{"F-RND-11", "F-CTL-10"},
		Title:      "a voice clip in the control chat is transcribed and answered there as a control question",
		Budget:     120 * time.Second,
		UserEnv:    map[string]string{"PIH_TEAMS_ASR_COMMAND": script},
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	q := s.Token("voice")
	enqueue(s, fakemodel.Text(answerFor(q)))
	if _, err := s.Graph.PostVoiceAsUser(control.ID, "question.ogg", []byte("what is "+q+"?")); err != nil {
		t.Fatal(err)
	}
	_, answered := s.WaitSUTMessage(control.ID, answerFor(q), commandLimit)
	prompt := modelPrompt(s, modelRequest(s, 1))
	calls := countPrompts(s, q)
	s.Check("the clip runs one control question and is answered", answered && calls == 1, "1 call, answered",
		fmt.Sprintf("calls=%d answered=%v", calls, answered), s.Transcript(control.ID, 6)...)
	s.Check("the prompt is the control envelope carrying the transcript",
		strings.HasPrefix(prompt, "[codex-helper-control]\n") && strings.Contains(prompt, "transcribed: what is "+q+"?"),
		"control envelope + transcript", clip(prompt, 300))
	s.Check("one control ACK", len(promptConfirmations(s, control.ID, controlQuestionAck)) == 1, "1 ACK",
		strings.Join(s.Transcript(control.ID, 4), " | "))
}
