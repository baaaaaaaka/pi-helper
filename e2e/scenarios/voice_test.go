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

// cxp chats/voice_test.go
func TestVoiceExternalCommand(t *testing.T) {
	harness.Parallel(t)
	dir := t.TempDir()
	mode := filepath.Join(dir, "mode")
	script := filepath.Join(dir, "asr.sh")
	// The recognizer reads its mode for each clip so a failure can be removed without a restart.
	body := `#!/bin/sh
case "$(cat "$(dirname "$0")/mode")" in
ok) printf 'transcribed: %s\n' "$(cat "$1")" ;;
empty) exit 0 ;;
native) echo "asr: error while loading shared libraries: libggml.so: cannot open shared object file: No such file or directory" >&2; exit 127 ;;
crash) echo "asr: recogniser crashed" >&2; exit 3 ;;
esac
`
	testOK(t, os.WriteFile(script, []byte(body), 0o700))
	testOK(t, os.WriteFile(mode, []byte("ok"), 0o600))
	s := newScenario(t, "chats", "VOICE", harness.Options{
		Guarantees: []string{"F-ATT-voice", "R-37", "R-22"},
		Title:      "voice clip transcribed by the external ASR command runs as a prompt; each failure class gets a visible reason and no Codex turn",
		Budget:     150 * time.Second,
		UserEnv:    map[string]string{"PIH_TEAMS_ASR_COMMAND": script},
	})
	modelCount(s, 2)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "voice")
	checkVoiceAnswer(s, work.ID, 1, "voice.ogg", "please list the files ", s.Token("voiceok"))
	checkVoiceFailures(s, work.ID, mode, script)
	testOK(t, os.WriteFile(mode, []byte("ok"), 0o600))
	checkVoiceAnswer(s, work.ID, 2, "again.ogg", "and again ", s.Token("again"))
}

func checkVoiceAnswer(s *scenario, chat string, seq int, name, text, token string) {
	s.T.Helper()
	enqueue(s, fakemodel.Text(answerFor(token)))
	msg, err := s.Graph.PostVoiceAsUser(chat, name, []byte(text+token))
	testOK(s.T, err)
	checkModelPrompt(s, seq, "transcribed: "+text+token)
	checkModelPrompt(s, seq, "Automatic local ASR transcript from Microsoft Teams media.")
	awaitMessage(s, chat, answerFor(token))
	var edited string
	for _, m := range s.Graph.Messages(chat) {
		if m.ID == msg.ID {
			edited = m.PlainText()
			break
		}
	}
	s.Check("the original audio message keeps its transcript and receipt", inOrder(edited, "transcribed:", "Request accepted."), "transcript and ACK", edited)
}

func checkVoiceFailures(s *scenario, chat, mode, script string) {
	s.T.Helper()
	cases := [...]struct{ mode, reason string }{
		{"empty", "no speech was recognised"},
		{"native", "cannot run on this machine"},
		{"crash", "voice recognition failed"},
		{"missing", "not set up"},
	}
	for i, c := range cases {
		testOK(s.T, os.WriteFile(mode, []byte(c.mode), 0o600))
		if c.mode == "missing" {
			testOK(s.T, os.Rename(script, script+".gone"))
		}
		seq := s.Graph.LastSeq()
		_, err := s.Graph.PostVoiceAsUser(chat, fmt.Sprintf("clip%d.ogg", i), []byte("words"))
		testOK(s.T, err)
		reply, ok := replyAfter(s, chat, seq, c.reason, commandLimit)
		s.Check("voice failure reports "+c.reason+" without a model call", ok && len(s.Model.RequestTimes()) == 1, c.reason+"; one call total",
			fmt.Sprintf("%s; %d calls", strings.TrimSpace(reply), len(s.Model.RequestTimes())))
		if c.mode == "missing" {
			testOK(s.T, os.Rename(script+".gone", script))
		}
	}
}
