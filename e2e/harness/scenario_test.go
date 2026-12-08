package harness_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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
		Title:    "writes to Graph through the seam",
		CPUScale: 0.8,
		Now:      func() time.Time { return now },
		Golden:   harness.GoldenOptions{Skip: "fixture asserts the transcript directly"},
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
	if s.Opts.CPUScale != 1 {
		t.Fatalf("CPU scale = %v, want 1", s.Opts.CPUScale)
	}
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

type teardownSUT struct {
	scenarioSUT
	stopped bool
}

func (s *teardownSUT) Running() bool { return !s.stopped }

func (s *teardownSUT) Instances() []harness.InstanceRecord {
	return []harness.InstanceRecord{{CPU: 6 * time.Second}}
}

func (s *teardownSUT) Stop(context.Context) error {
	s.stopped = true
	return nil
}

func TestTeardownVerdictIncludesExternalChecks(t *testing.T) {
	const child = "PIH_TEST_TEARDOWN_FIXTURE"
	if mode := os.Getenv(child); mode != "" {
		failTeardownCheck(t, mode)
		return
	}
	for _, mode := range []string{"golden", "model"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTeardownVerdictIncludesExternalChecks$")
			cmd.Env = append(cmd.Environ(), child+"="+mode, "E2E_REPORT_DIR="+dir)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("fixture exit = %v\n%s", err, output)
			}
			data, err := os.ReadFile(filepath.Join(dir, "TEARDOWN-FIXTURE.json"))
			if err != nil {
				t.Fatalf("read verdict: %v\n%s", err, output)
			}
			var verdict harness.Verdict
			if err := json.Unmarshal(data, &verdict); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"golden": "mismatch", "model": "match"}[mode]
			if verdict.Pass || verdict.Golden != want {
				t.Fatalf("verdict = %+v\n%s", verdict, output)
			}
			if verdict.CPUSeconds != 6 || verdict.CPUScale != 1.5 || verdict.ReferenceCPUSeconds != 4 ||
				verdict.Invariants[harness.InvCPUBudget] != "ok" {
				t.Fatalf("CPU verdict = %+v", verdict)
			}
		})
	}
}

func failTeardownCheck(t *testing.T, mode string) {
	sut := new(teardownSUT)
	checked := false
	harness.NewScenario(t, "TEARDOWN-FIXTURE", harness.Options{
		NoStart:    true,
		CPUScale:   1.5,
		Now:        func() time.Time { return time.Unix(100, 0) },
		Factory:    func(harness.SUTConfig) (harness.SUT, error) { return sut, nil },
		Invariants: harness.Invariants{Waive: map[string]string{harness.InvIdleQuiet: "fixture runs no process"}},
		CheckModel: func() {
			if !sut.stopped || checked {
				t.Fatal("model check must run once after stopping")
			}
			checked = true
			if mode == "model" {
				t.Error("model call mismatch")
			}
		},
		Golden: harness.GoldenOptions{Compare: func(actual string) (string, error) {
			if !checked || !strings.HasPrefix(actual, "# TEARDOWN-FIXTURE:") {
				return "", errors.New("missing model check or transcript")
			}
			if mode == "golden" {
				return "fixture diff", nil
			}
			return "", nil
		}},
	})
}
