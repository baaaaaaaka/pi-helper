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

// cxp turns/capacity_window_test.go
func TestCapacityWindowResetsAfterProgress(t *testing.T) {
	harness.Parallel(t)
	const retryWindow = 5 * time.Second
	s := newScenario(t, "turns", "CAP-WINDOW", harness.Options{
		Guarantees: []string{"capacity-retry-5min", "UX:H3", "UX:H4"}, Budget: 100 * time.Second,
		Seam:  harness.Seam{Knobs: map[string]string{"CapacityRetry": retryWindow.String(), "CapacityBackoff": "300ms"}},
		Title: "capacity error, then a continuation that works longer than the retry window and hits capacity again: retried again, answered once",
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "capwindow")
	token := s.Token("capwin")
	progress := "Step one of the long task is done."
	answer := "Finished the long task " + token
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	testOK(t, s.Model.Enqueue(fakemodel.Reply{Status: 529, Error: overloadedMessage}))
	enqueue(s, fakemodel.Text(progress), gate, fakemodel.StreamError(overloadedMessage))
	enqueue(s, fakemodel.Text(answer))
	post(s, work.ID, "Long task hit by capacity twice "+token)
	checkModelPrompt(s, 1, token)
	awaitBarrier(s, gate)
	// The observation uses the production retry clock and real Graph events.
	waitElapsedReads(s, control.ID, retryWindow)
	gate.Release()
	checkCapacitySuccess(s, work.ID, answer)
}

func waitElapsedReads(s *scenario, chat string, window time.Duration) {
	s.T.Helper()
	const maxPolls = 100
	seq := s.Graph.LastSeq()
	start := time.Now()
	for range maxPolls {
		next, ok := s.WaitPolled(chat, seq, commandLimit)
		if !ok {
			s.T.Fatal("polling stopped before the requested observation")
		}
		if time.Since(start) >= window {
			return
		}
		seq = next
	}
	s.T.Fatal("poll limit reached before observing the retry window")
}

// cxp turns/retry_status_test.go
func TestPiRetryStatus(t *testing.T) {
	harness.Parallel(t)
	const window = 3 * time.Second
	s := newScenario(t, "turns", "RETRY-STATUS", harness.Options{
		Guarantees: []string{"F-TRN-15", "UX:H3"}, Budget: 100 * time.Second, NoStart: true,
		Seam:  harness.Seam{Knobs: map[string]string{"RetryStatus": window.String()}},
		Title: "Pi reconnects within a turn: a \"Connection dropped. Pi is reconnecting.\" status with Pi's message and reason, at most once per RetryStatus per turn, then the answer",
	})
	modelCount(s, 4)
	setNativeRetries(s)
	s.StartSUT()
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "retry")
	token := s.Token("retry")
	answer := "Answered after reconnecting " + token
	const secret = "s3cr3t-token"
	detail := "stream disconnected before completion: http://127.0.0.1:41234/_cxp/" + secret + "/v1/chat/completions"
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	testOK(t, s.Model.Enqueue(
		fakemodel.Reply{Status: 529, Error: detail}, fakemodel.Reply{Status: 529, Error: detail},
		fakemodel.Reply{Steps: []fakemodel.Step{gate, fakemodel.StreamError(detail)}},
		fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text(answer)}},
	))
	post(s, work.ID, "A task over a flaky connection "+token)
	const status = "Connection dropped. Pi is reconnecting."
	awaitBarrier(s, gate)
	awaitMessage(s, work.ID, status)
	waitElapsedReads(s, control.ID, window)
	s.Check("the second retry is rate-limited", countIn(s, work.ID, status) == 1, "1",
		fmt.Sprint(s.Transcript(work.ID, 8)))
	gate.Release()
	awaitMessage(s, work.ID, answer)
	awaitMessage(s, control.ID, token)
	got := s.SUTMessagesContaining(work.ID, status)
	s.Check("two reconnect statuses across the rate-limit windows", len(got) == 2, "2", fmt.Sprint(got))
	for i, msg := range got {
		text := msg.PlainText()
		s.Check("the diagnostic identifies the native retry and redacts the proxy token",
			strings.Contains(text, fmt.Sprintf("Reconnecting... %d/3", 1+2*i)) && strings.Contains(text, "stream disconnected") &&
				!strings.Contains(text, secret), "redacted reason", clip(text, 400))
	}
	s.Check("final appears once after retry statuses", inOrder(scenarioChatText(s, work.ID), status, answer) &&
		countIn(s, work.ID, answer) == 1, "statuses then 1 final", fmt.Sprint(s.Transcript(work.ID, 12)))
}

func setNativeRetries(s *scenario) {
	s.T.Helper()
	path := filepath.Join(s.Env.PiHome, "settings.json")
	config := readSettings(s.T, path)
	config["retry"] = map[string]any{"enabled": true, "maxRetries": 3, "baseDelayMs": 10}
	data, err := json.Marshal(config)
	testOK(s.T, err)
	testOK(s.T, os.WriteFile(path, data, 0o600))
}
