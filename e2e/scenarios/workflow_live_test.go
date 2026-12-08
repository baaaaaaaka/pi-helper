package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp notify/workflow_live_test.go
func TestWorkflowToggledWhileRunning(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "notify", "WORKFLOW-LIVE", harness.Options{
		Guarantees: []string{"R-49", "F-RND-6", "owner-notify-every-final"},
		Title:      "`cxp teams workflow enable/disable` while the helper runs: applied without a restart; each final notifies once (mention, card, mention)",
		Budget:     150 * time.Second,
	})
	modelCount(s, 3)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "wflive")
	instance := s.SUT.Instance()

	c1, m1 := workflowFinal(s, control.ID, work.ID, 1)
	s.Check("cards off: the final is announced by one control-chat @mention", c1 == 0 && m1 == 1, "0 cards, 1 mention", fmt.Sprintf("%d cards, %d mentions", c1, m1))

	dir := filepath.Join(s.Env.Home, ".config", "cxp-e2e-workflow")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "webhook-url")
	if err := os.WriteFile(secret, []byte(s.Graph.NewWorkflowWebhook()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := s.RunCLI(40*time.Second, "teams", "workflow", "enable", "--webhook-url-file", secret)
	s.Check("`teams workflow enable` while running is applied by the running helper", code == 0 && strings.Contains(out, "applied the change"),
		"exit 0, \"applied the change\"", fmt.Sprintf("exit %d: %s", code, clip(out, 400)))
	c2, m2 := workflowFinal(s, control.ID, work.ID, 2)
	s.Check("cards on: the next final is announced by one card and no mention", c2 == 1 && m2 == 0, "1 card, 0 mentions", fmt.Sprintf("%d cards, %d mentions", c2, m2))

	out, code = s.RunCLI(40*time.Second, "teams", "workflow", "disable")
	s.Check("`teams workflow disable` while running is applied by the running helper", code == 0 && strings.Contains(out, "applied the change"),
		"exit 0, \"applied the change\"", fmt.Sprintf("exit %d: %s", code, clip(out, 400)))
	c3, m3 := workflowFinal(s, control.ID, work.ID, 3)
	s.Check("cards off again: the next final is announced by one mention", c3 == 0 && m3 == 1, "0 cards, 1 mention", fmt.Sprintf("%d cards, %d mentions", c3, m3))

	s.Check("the helper was not restarted", instance == s.SUT.Instance(), instance, s.SUT.Instance())
}

func workflowFinal(s *scenario, control, work string, i int) (cards, mentions int) {
	tok := s.Token(fmt.Sprintf("final%d", i))
	seen := map[string]bool{}
	for _, m := range ownerMentions(s, nil) {
		seen[m.ID] = true
	}
	cardsBefore := len(s.Graph.WorkflowCards())
	answerPrompt(s, work, "Short question "+tok, tok)
	s.Poll(15*time.Second, func() bool { return len(s.Graph.WorkflowCards()) > cardsBefore || len(ownerMentions(s, seen)) > 0 })
	pollAfter(s, control)
	for _, c := range s.Graph.WorkflowCards()[cardsBefore:] {
		if c.Status >= 200 && c.Status < 300 {
			cards++
		}
	}
	return cards, len(ownerMentions(s, seen))
}
