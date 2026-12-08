//go:build unix

package scenarios

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp edits/edits_test.go
func TestVoiceTranscriptEdit(t *testing.T) {
	if os.Getenv(containerEnv) != "1" {
		t.Skip("real Pi scenarios run in a disposable offline container")
	}
	harness.Parallel(t)
	script, release := voiceReleaseGate(t)
	s := newScenario(t, "edits", "EDIT-VOICE", harness.Options{
		Guarantees: []string{"F-RND-11"},
		Title:      "voice messages keep their initial receipt; a successful transcription adds one transcript under the clip",
		Budget:     120 * time.Second,
		UserEnv:    map[string]string{"PIH_TEAMS_ASR_COMMAND": script},
	})
	modelCount(s, 1)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "voice-edit")
	token := s.Token("voice")
	text := "please list the files " + token
	enqueue(s, fakemodel.Text(answerFor(token)))
	clip, err := s.Graph.PostVoiceAsUser(work.ID, "voice.ogg", []byte(text))
	testOK(t, err)
	initial, accepted := waitEdited(s, work.ID, clip.ID, "Request accepted.", commandLimit)
	s.Check("the original receipt precedes ASR", accepted && !strings.Contains(initial.PlainText(), "transcribed:"),
		"receipt without a transcript", initial.PlainText())
	_, err = fmt.Fprintln(release, "release")
	testOK(t, err)
	checkModelPrompt(s, 1, "transcribed: "+text)
	awaitMessage(s, work.ID, answerFor(token))
	awaitMessage(s, control.ID, "✅ Pi finished")
	checkVoiceTranscriptEdit(s, clip, text)

	silent, err := s.Graph.PostVoiceAsUser(work.ID, "quiet.ogg", []byte("silence"))
	testOK(t, err)
	awaitMessage(s, work.ID, "no speech was recognised")
	msg, _ := message(s, work.ID, silent.ID)
	s.Check("silence adds a receipt without a transcript", msg.PatchCount == 1 && !strings.Contains(msg.PlainText(), "Speech-to-text transcript"),
		"one receipt, no transcript", fmt.Sprintf("%d edits: %q", msg.PatchCount, msg.PlainText()))
}

func voiceReleaseGate(t *testing.T) (string, *os.File) {
	t.Helper()
	dir := t.TempDir()
	gate := filepath.Join(dir, "release")
	testOK(t, exec.CommandContext(t.Context(), "mkfifo", "-m", "600", gate).Run())
	release, err := os.OpenFile(gate, os.O_RDWR, 0)
	testOK(t, err)
	t.Cleanup(func() { testOK(t, release.Close()) })
	script := filepath.Join(dir, "asr.sh")
	const body = `#!/bin/sh
case "$(cat "$1")" in
*silence*) exit 0 ;;
esac
IFS= read -r released < "$(dirname "$0")/release"
printf 'transcribed: %s\n' "$(cat "$1")"
`
	testOK(t, os.WriteFile(script, []byte(body), 0o700))
	return script, release
}

func checkVoiceTranscriptEdit(s *scenario, clip fakegraph.Message, transcript string) {
	got, found := waitEdited(s, clip.ChatID, clip.ID, "transcribed: "+transcript, commandLimit)
	plain := harness.NormalizeSpace(got.PlainText())
	s.Check("the edited message retains its original clip and transcript heading",
		found && strings.HasPrefix(plain, "🧑‍💻 User:") && strings.Contains(plain, "Clip: voice.ogg") &&
			strings.Contains(plain, "Speech-to-text transcript (automatic; may contain recognition errors):") &&
			len(got.Attachments) == len(clip.Attachments) && strings.Contains(got.Content, "<attachment"),
		"user label, clip attachment and transcript", plain)
	user, helper, separated := strings.Cut(got.Content, "<hr/>")
	s.Check("one transcript belongs to the user section and one receipt to the helper section",
		separated && got.PatchCount == 2 && strings.Count(user, "transcribed: "+transcript) == 1 &&
			strings.Count(helper, "Request accepted") == 1 && !strings.Contains(helper, "transcribed:"),
		"two edits with transcript and receipt in order", got.Content)
}
