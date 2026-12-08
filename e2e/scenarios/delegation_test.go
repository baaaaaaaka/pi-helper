package scenarios

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

type delegateCandidate struct {
	MachineID string `json:"machine_id"`
	Label     string `json:"label"`
	State     string `json:"state"`
	Accepting bool   `json:"accepting"`
	Token     string `json:"candidate_token"`
}

type delegateResolution struct {
	Action     string              `json:"action"`
	Candidates []delegateCandidate `json:"candidates"`
}

type delegateRecord struct {
	Kind   string `json:"kind"`
	ID     string `json:"delegation_id"`
	Status string `json:"status"`
	Body   string `json:"body"`
}

type delegateStatus struct {
	ID        string          `json:"delegation_id"`
	Status    string          `json:"status"`
	MachineID string          `json:"machine_id"`
	Terminal  *delegateRecord `json:"terminal"`
}

const delegationFixtureHost = "delegation-fixture-host"

func delegationScenario(t *testing.T, id, title string, guarantees []string, golden harness.GoldenOptions) *scenario {
	s := newScenario(t, "delegation", id, harness.Options{
		Guarantees: guarantees, Title: title, Budget: 150 * time.Second,
		Args: []string{"--machine-registry"}, Golden: golden,
		Hostname: delegationFixtureHost, Seam: harness.Seam{Hostname: delegationFixtureHost},
		UserEnv: map[string]string{"PIH_TEAMS_MACHINE_LABEL": harness.MachineLabel},
	})
	modelCount(s, 1)
	return s
}

// cxp delegation/delegation_test.go
func TestDelegationRoundTrip(t *testing.T) {
	harness.Parallel(t)
	s := delegationScenario(t, "DELEG-RT", "delegated request runs once and gets one complete result",
		[]string{"F-XM-2", "F-XM-3", "R-1", "R-2"}, harness.GoldenOptions{})
	runDelegationRoundTrip(s)
}

func TestDelegationNamespaceAndReplay(t *testing.T) {
	harness.Parallel(t)
	s := delegationScenario(t, "DELEG-PIH", "only Pi workers are offered and a replay is never run twice",
		[]string{"UX:K3", "F-XM-3", "R-2"}, harness.GoldenOptions{Skip: "Pi namespace and explicit duplicate request have dedicated assertions"})
	as := delegationRequester(s)
	const foreign = "machine:foreign-cxp"
	foreignChat := seedForeignCandidate(s, foreign)
	var resolution delegateResolution
	if !delegationJSON(s, as, &resolution, "resolve", "--query", "foreign-cxp-host") {
		t.Fatal("foreign registry probe failed")
	}
	for _, candidate := range resolution.Candidates {
		if candidate.MachineID == foreign || candidate.Label == "foreign-cxp-host" {
			t.Fatalf("foreign machine was returned: %s", candidate.Label)
		}
	}
	s.Check("the foreign machine cannot be selected", resolution.Action != "start", "no matching candidate", resolution.Action)
	if reqs := s.Graph.Requests(fakegraph.RequestFilter{ChatID: foreignChat}); len(reqs) != 0 {
		t.Fatalf("Pi accessed the foreign registry chat: %v", reqs)
	}

	job, inbox, token := runDelegationRoundTrip(s)
	repostDelegation(s, inbox, job)
	pollAfter(s, inbox)
	assertDelegationRecords(s, job)
	s.Check("the reposted request triggers no duplicate call", countPrompts(s, token) == 1, "1 call", fmt.Sprint(countPrompts(s, token)))
}

func runDelegationRoundTrip(s *scenario) (jobID, inbox, token string) {
	s.T.Helper()
	as := delegationRequester(s)
	worker := resolveDelegationWorker(s, as)
	before := knownChats(s)
	token = s.Token("deleg")
	enqueue(s, fakemodel.Text(answerFor(token)))
	job := startDelegation(s, as, worker, "Report the build status "+token)
	checkModelPrompt(s, 1, token)
	terminal := waitDelegation(s, as, job.ID)
	s.Check("one completed result carries the Pi answer", terminal.Status == "complete" && terminal.Terminal != nil &&
		strings.Contains(terminal.Terminal.Body, answerFor(token)), answerFor(token), fmt.Sprint(terminal.Terminal))
	inbox = assertDelegationRecords(s, job.ID)
	for _, chat := range s.Graph.Chats() {
		if !before[chat.ID] && chat.ID != inbox {
			s.T.Errorf("delegation created work chat %q", chat.Topic)
		}
	}
	return job.ID, inbox, token
}

// cxp delegation/delegation_test.go
func TestDelegationRestartMidTask(t *testing.T) {
	harness.Parallel(t)
	s := delegationScenario(t, "DELEG-RESTART", "delegated task interrupted by a restart: not re-run, one terminal result",
		[]string{"F-XM-3", "R-5", "R-4"}, harness.GoldenOptions{})
	as := delegationRequester(s)
	worker := resolveDelegationWorker(s, as)
	token := s.Token("deleg-long")
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	enqueue(s, gate)
	job := startDelegation(s, as, worker, "Run the long migration "+token)
	awaitBarrier(s, gate)
	checkModelPrompt(s, 1, token)
	s.StopSUT()
	var stopped delegateResolution
	if delegationJSON(s, as, &stopped, "resolve", "--query", harness.MachineLabel) {
		for _, item := range stopped.Candidates {
			s.Check("stopped helper does not accept delegation", item.MachineID != worker.MachineID || !item.Accepting,
				"worker unavailable", fmt.Sprint(item))
		}
	}
	s.StartSUT()
	terminal := waitDelegation(s, as, job.ID)
	body := ""
	if terminal.Terminal != nil {
		body = terminal.Terminal.Body
	}
	s.Check("the blocked result describes interruption", terminal.Status == "blocked" && strings.Contains(strings.ToLower(body), "interrupt"),
		"blocked by restart", body)
	s.StopSUT()
	s.StartSUT()
	inbox := assertDelegationRecords(s, job.ID)
	pollAfter(s, inbox)
	assertDelegationRecords(s, job.ID)
	s.Check("interrupted job was not rerun", countPrompts(s, token) == 1, "1 call", fmt.Sprint(countPrompts(s, token)))
}

func delegationRequester(s *scenario) harness.CLIAs {
	home := filepath.Join(s.Env.Root, "requester")
	state, config := filepath.Join(home, ".local", "state"), filepath.Join(home, ".config")
	for _, dir := range [...]string{home, state, config} {
		testOK(s.T, os.MkdirAll(dir, 0o700))
	}
	return harness.CLIAs{Hostname: "requester-host", Env: map[string]string{
		"HOME": home, "XDG_STATE_HOME": state, "XDG_CONFIG_HOME": config,
		"XDG_CACHE_HOME": filepath.Join(home, ".cache"), "XDG_DATA_HOME": filepath.Join(home, ".local", "share"),
		"PIH_STATE_DIR": filepath.Join(state, "pih"), "PIH_CONFIG": filepath.Join(config, "pih", "config.json"),
		"PIH_TEAMS_MACHINE_LABEL": "requester",
	}}
}

func delegationJSON(s *scenario, as harness.CLIAs, value any, args ...string) bool {
	s.T.Helper()
	cmd := append(append([]string{"delegate"}, args...), "--json")
	out := s.RunCLIAs(commandLimit, as, cmd...)
	if out.Code != 0 {
		if !as.Poll {
			s.T.Errorf("pih %s: exit %d: %s", strings.Join(cmd, " "), out.Code, out.Combined)
		}
		return false
	}
	err := json.Unmarshal([]byte(out.Stdout), value)
	if err != nil && !as.Poll {
		s.T.Errorf("pih %s did not return JSON: %v", strings.Join(cmd, " "), err)
	}
	return err == nil
}

func resolveDelegationWorker(s *scenario, as harness.CLIAs) delegateCandidate {
	s.T.Helper()
	readyControlChat(s)
	args := []string{"resolve", "--query", harness.MachineLabel}
	var resolution delegateResolution
	poll := as
	poll.Poll = true
	s.Require("requester can find the pih worker", commandLimit, func() (bool, string) {
		if !delegationJSON(s, poll, &resolution, args...) {
			return false, "pih delegate resolve did not return candidates"
		}
		for _, c := range resolution.Candidates {
			if strings.Contains(c.Label, harness.MachineLabel) && c.Accepting && c.State == "online" && c.Token != "" {
				return true, c.Label
			}
		}
		return false, fmt.Sprint(resolution.Candidates)
	})
	if delegationJSON(s, as, &resolution, args...) {
		for _, c := range resolution.Candidates {
			if strings.Contains(c.Label, harness.MachineLabel) && c.Accepting && c.State == "online" && c.Token != "" {
				return c
			}
		}
	}
	s.T.Fatal("online pih worker disappeared from the result")
	return delegateCandidate{}
}

func startDelegation(s *scenario, as harness.CLIAs, c delegateCandidate, objective string) delegateStatus {
	s.T.Helper()
	words := strings.Fields(objective)
	task := filepath.Join(s.Env.Root, "task-"+words[len(words)-1]+".json")
	spec, err := json.Marshal(map[string]string{"title": "E2E delegated task", "objective": objective})
	testOK(s.T, err)
	testOK(s.T, os.WriteFile(task, spec, 0o600))
	var status delegateStatus
	if !delegationJSON(s, as, &status, "start", "--candidate-token", c.Token, "--task-file", task,
		"--source-session", "src-session-1", "--source-turn", "src-turn-1") || status.ID == "" {
		s.T.Fatal("delegation command returned no ID")
	}
	s.Check("delegation is assigned to the resolved pih worker", status.MachineID == c.MachineID, c.MachineID, status.MachineID)
	return status
}

func waitDelegation(s *scenario, as harness.CLIAs, id string) delegateStatus {
	var status delegateStatus
	poll := as
	poll.Poll = true
	args := []string{"status", "--id", id}
	s.Require("a terminal delegation result is visible", commandLimit, func() (bool, string) {
		status = delegateStatus{}
		return delegationJSON(s, poll, &status, args...) && status.Terminal != nil, status.Status
	})
	delegationJSON(s, as, &status, args...)
	return status
}

func parseDelegationRecord(text string) (delegateRecord, bool) {
	const marker = "PIH_DELEGATION_RECORD_V1 "
	_, encoded, ok := strings.Cut(text, marker)
	if !ok {
		return delegateRecord{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return delegateRecord{}, false
	}
	var record delegateRecord
	err = json.Unmarshal(raw, &record)
	return record, err == nil
}

func assertDelegationRecords(s *scenario, id string) string {
	s.T.Helper()
	var inbox string
	counts := map[string]int{}
	for _, chat := range s.Graph.Chats() {
		for _, msg := range s.Graph.Messages(chat.ID) {
			if r, ok := parseDelegationRecord(msg.PlainText()); ok && r.ID == id {
				inbox = chat.ID
				counts[r.Kind]++
			}
		}
	}
	if inbox == "" {
		s.T.Fatalf("no inbox records for delegation %s", id)
	}
	for _, msg := range s.Graph.Messages(inbox) {
		if _, ok := parseDelegationRecord(msg.PlainText()); !ok {
			s.T.Errorf("delegation inbox contains a non-protocol message: %q", msg.PlainText())
		}
	}
	for _, kind := range [...]string{"pih.delegation.claim.v1", "pih.delegation.result.v1"} {
		s.Check("one "+kind, counts[kind] == 1, "1", fmt.Sprint(counts))
	}
	return inbox
}

func repostDelegation(s *scenario, inbox, job string) {
	s.T.Helper()
	for _, msg := range s.Graph.Messages(inbox) {
		r, ok := parseDelegationRecord(msg.PlainText())
		if ok && r.ID == job && r.Kind == "pih.delegation.request.v1" {
			_, err := s.Graph.PostHTMLAsUser(inbox, msg.Content)
			testOK(s.T, err)
			return
		}
	}
	s.T.Fatal("the original delegation request was not in the inbox")
}

func seedForeignCandidate(s *scenario, machineID string) string {
	rec, err := json.Marshal(map[string]any{
		"kind": "cxp.machine-card.v1", "machine_id": machineID, "machine_label": "foreign-cxp-host",
		"accepting": true, "sequence": 1, "inbox_ref": "cxp-inbox-foreign", "ttl_seconds": 900,
	})
	testOK(s.T, err)
	chat := s.Graph.SeedChat("19:foreign-registry@thread.v2", "CXP Machine Registry")
	post(s, chat.ID, "CXP_REGISTRY_CARD_V1 "+base64.RawURLEncoding.EncodeToString(rec))
	return chat.ID
}
