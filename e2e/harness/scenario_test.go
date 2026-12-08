package harness_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

type scenarioSUT struct {
	client *http.Client
	token  string
	chat   string
}

func (s *scenarioSUT) Name() string                      { return "fixture" }
func (s *scenarioSUT) Instance() string                  { return "pih-fixture-1" }
func (s *scenarioSUT) Output() string                    { return "" }
func (s *scenarioSUT) ExitErr() error                    { return nil }
func (s *scenarioSUT) Running() bool                     { return false }
func (s *scenarioSUT) Stop(context.Context) error        { return nil }
func (s *scenarioSUT) Crash(context.Context) error       { return nil }
func (s *scenarioSUT) Restart(ctx context.Context) error { return s.Start(ctx) }

func (s *scenarioSUT) Start(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://graph.microsoft.com/v1.0/chats/"+s.chat+"/messages",
		strings.NewReader(`{"body":{"contentType":"html","content":"<p><strong>🤖 ✅ Pi answer:</strong></p><p>fixture answer</p>"}}`))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.token)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func TestScenarioTranscribesTheGraphRequestOverTheSeam(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := harness.NewScenario(t, "HARNESS-FIXTURE", harness.Options{
		Title:  "writes to Graph through the seam",
		Now:    func() time.Time { return now },
		Golden: harness.GoldenOptions{Skip: "fixture asserts the transcript directly"},
		Factory: func(cfg harness.SUTConfig) (harness.SUT, error) {
			env := cfg.ProcessEnv("pih-fixture-1")
			seam, err := testseam.Load(func(key string) (string, bool) {
				for _, item := range env {
					if v, ok := strings.CutPrefix(item, key+"="); ok {
						return v, true
					}
				}
				return "", false
			})
			if err != nil {
				return nil, err
			}
			token, _ := cfg.Graph.IssueTokens("fixture")
			chat := cfg.Graph.CreateMeetingChatAsUser("🏠 Pi Control - e2ehost")
			return &scenarioSUT{client: seam.Client(&http.Client{}), token: token, chat: chat.ID}, nil
		},
	})
	got := s.GoldenTranscript()
	for _, want := range []string{`== chat <chat:1> "🏠 Pi Control - e2ehost"`, "-- <msg:1> helper (html)", "<p>fixture answer</p>"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	reqs := s.Graph.Requests(fakegraph.RequestFilter{})
	if len(reqs) != 1 || reqs[0].Instance != "pih-fixture-1" || reqs[0].Status != 201 {
		t.Fatalf("requests: %+v", reqs)
	}
}
