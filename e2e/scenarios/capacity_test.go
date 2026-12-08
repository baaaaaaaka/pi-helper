package scenarios

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const overloadedMessage = "Selected model is at capacity. Please try a different model."

// cxp turns/capacity_retry_test.go. The provider retries before pih resumes the turn.
func TestCapacityRetryWithinFiveMinutes(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "CAP-RETRY", harness.Options{
		Guarantees: []string{"capacity-retry-5min", "UX:H3", "UX:H4"},
		Title:      "capacity error twice, then success: retried automatically, answered once within 5 min of the first error",
		NoStart:    true,
		Budget:     120 * time.Second,
	})
	modelCount(s, 3)
	path := filepath.Join(s.Env.PiHome, "settings.json")
	config := readSettings(t, path)
	config["retry"] = map[string]any{"enabled": true, "maxRetries": 2, "baseDelayMs": 1}
	data, err := json.Marshal(config)
	testOK(t, err)
	testOK(t, os.WriteFile(path, data, 0o600))
	s.StartSUT()

	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "capacity")
	token := s.Token("capacity")
	answer := "Recovered after the capacity wait " + token
	busy := fakemodel.Reply{Status: 529, Error: overloadedMessage}
	testOK(t, s.Model.Enqueue(busy, busy, fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text(answer)}}))
	post(s, work.ID, "Task hit by capacity "+token)
	const expectedAttempts = 3
	for i := 1; i <= expectedAttempts; i++ {
		checkModelPrompt(s, i, token)
		checkModelProfile(s, i, "probe", "medium")
	}
	checkCapacitySuccess(s, work.ID, answer)
}

// cxp turns/capacity_continue_test.go. Pi's own retry is disabled to exercise pih recovery.
func TestCapacityContinuesAfterProviderRetryExhaustion(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "CAP-CONTINUE", harness.Options{
		Guarantees: []string{"capacity-retries-continue"},
		Title:      "capacity: after Pi records the input, provider failures resume with `continue`",
		Budget:     90 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "capcontinue")
	token := s.Token("capcont")
	answer := "Answered after continuing " + token
	testOK(t, s.Model.Enqueue(
		fakemodel.Reply{Status: 529, Error: overloadedMessage},
		fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.StreamError(overloadedMessage)}},
		fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text(answer)}},
	))
	post(s, work.ID, "Task refused then accepted at capacity "+token)
	checkModelPrompt(s, 1, token)
	for _, seq := range []int{2, 3} {
		req := modelRequest(s, seq)
		prompt := modelPrompt(s, req)
		s.Check(fmt.Sprintf("accepted input resumes with continue on attempt %d", seq),
			req.Path == "/v1/chat/completions" && prompt == "continue" && strings.Count(req.Body, token) == 1,
			"continue with the original prompt present once in the history", clip(prompt, 500))
	}
	checkCapacitySuccess(s, work.ID, answer)
}

func checkCapacitySuccess(s *scenario, chat, answer string) {
	s.T.Helper()
	awaitMessage(s, chat, answer)
	pollAfter(s, chat)
	s.Check("automatic recovery writes one final", len(s.SUTMessagesContaining(chat, answer)) == 1, "1 final",
		fmt.Sprint(s.Transcript(chat, 8)))
	for _, m := range s.SUTMessages(chat) {
		text := strings.ToLower(m.PlainText())
		if strings.Contains(text, "failed") || strings.Contains(text, "could not") || strings.Contains(text, "over capacity") {
			s.T.Errorf("successful retry left a terminal failure: %s", m.PlainText())
		}
	}
}
