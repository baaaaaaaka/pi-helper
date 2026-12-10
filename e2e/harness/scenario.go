package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
)

// Check is one assertion outcome.
type Check struct {
	Name     string   `json:"name"`
	Pass     bool     `json:"pass"`
	Expected string   `json:"expected"`
	Observed string   `json:"observed"`
	Evidence []string `json:"evidence,omitempty"`
}

// Verdict is the structured result of one scenario.
type Verdict struct {
	Scenario   string   `json:"scenario"`
	Guarantees []string `json:"guarantees"`
	Title      string   `json:"title"`
	SUT        string   `json:"sut"`
	Pass       bool     `json:"pass"`
	Seconds    float64  `json:"seconds"`
	Checks     []Check  `json:"checks"`
	Notes      []string `json:"notes,omitempty"`
	Violations []string `json:"violations,omitempty"`
	Blocked    []string `json:"blocked,omitempty"`
	Requests   int      `json:"requests"`
	Routes     []string `json:"routes,omitempty"`
	// Invariants are the teardown invariant results (name: "ok",
	// "waived: <reason>", "not checked: <reason>" or the failures).
	Invariants map[string]string `json:"invariants,omitempty"`
	// Golden is "match", "updated", "written" or "mismatch".
	Golden              string        `json:"golden,omitempty"`
	CPUSeconds          float64       `json:"cpu_seconds"`
	CPUScale            float64       `json:"cpu_scale"`
	ReferenceCPUSeconds float64       `json:"reference_cpu_seconds"`
	InstanceCPU         []instanceCPU `json:"instance_cpu,omitempty"`
	OutputTail          string        `json:"output_tail,omitempty"`
}

type instanceCPU struct {
	Tag     string  `json:"tag"`
	Seconds float64 `json:"cpu_seconds"`
}

// Options configures a scenario.
type Options struct {
	Guarantees []string
	Title      string
	Budget     time.Duration // whole-scenario time budget (default 60s)
	CPUScale   float64       // calibrated ratio of local to reference CPU time (default 1)
	Interval   time.Duration // fast timing base of the seam (default 250ms)
	Graph      fakegraph.Options
	Factory    SUTFactory
	Binary     string
	Hostname   string // actual host to normalize in transcript evidence
	Model      *fakemodel.Server
	Now        func() time.Time
	After      func(time.Duration) <-chan time.Time
	NoStart    bool
	// Seam is the scenario's test-seam setting: production timing, named
	// waits, host name (the endpoint and instance are always set).
	Seam Seam
	// Args are extra `pih teams run` flags (e.g. "--machine-registry").
	Args []string
	// UserEnv are environment variables a user could set for the helper
	// (e.g. PIH_TEAMS_ASR_COMMAND, PATH). Test switches (E2E_*,
	// PIH_TEST_*) are refused: the seam is the only one.
	UserEnv map[string]string
	// WorkflowWebhook gives the owner a Teams Workflow webhook (served by
	// the fake) and enables it with `pih teams workflow enable
	// --webhook-url-file` before the helper starts.
	WorkflowWebhook bool
	// Invariants adjusts the teardown invariants (invariants.go).
	Invariants Invariants
	// Golden adjusts the transcript golden (golden.go).
	Golden GoldenOptions
	// CheckModel verifies the model requests after all SUT instances stop.
	CheckModel func()
}

// Scenario owns one isolated run.
type Scenario struct {
	T     *testing.T
	ID    string
	Opts  Options
	Graph *fakegraph.Server
	Env   *Env
	Model *fakemodel.Server
	SUT   SUT
	// WorkflowWebhookURL is the owner's webhook when Options.WorkflowWebhook.
	WorkflowWebhookURL string
	started            time.Time
	budget             time.Time
	checks             []Check
	notes              []string
	dumped             bool
	ctx                context.Context
	cancel             context.CancelFunc

	mu      sync.Mutex
	suts    []SUT // the SUT and every peer, for teardown
	cli     []CLIRun
	tokens  int
	verdict *Verdict
	history []historyFixture
	order   [][]string
}

// NewScenario builds the fake world and the SUT and (unless NoStart) starts
// the SUT.
func NewScenario(t *testing.T, id string, opts Options) *Scenario {
	t.Helper()
	if opts.Budget <= 0 {
		opts.Budget = 60 * time.Second
	}
	if !(opts.CPUScale >= 0 && opts.CPUScale <= math.MaxFloat64) {
		t.Fatalf("harness: invalid CPU scale %v", opts.CPUScale)
	}
	opts.CPUScale = max(1, opts.CPUScale)
	if opts.Interval <= 0 {
		opts.Interval = 250 * time.Millisecond
	}
	if opts.Factory == nil {
		if opts.Binary == "" {
			t.Fatal("harness: set a SUT factory or binary")
		}
		opts.Factory = ProcessFactory(opts.Binary)
	}
	opts.setClock()
	for k := range opts.UserEnv {
		if strings.HasPrefix(k, "E2E_") || strings.HasPrefix(k, "PIH_TEST") {
			t.Fatalf("harness: UserEnv %s is a test switch; use Options.Seam", k)
		}
	}
	if err := opts.Invariants.validate(); err != nil {
		t.Fatalf("harness: %v", err)
	}
	if err := opts.Golden.validate(); err != nil {
		t.Fatalf("harness: %v", err)
	}
	g := fakegraph.New(opts.Graph)
	t.Cleanup(g.Close)
	env := newEnv(t, g, opts.Now)
	started := opts.Now()
	ctx, cancel := context.WithCancel(context.Background())
	s := &Scenario{
		T: t, ID: id, Opts: opts, Graph: g, Env: env, Model: opts.Model,
		started: started, budget: started.Add(opts.Budget), ctx: ctx, cancel: cancel,
	}
	sut, err := opts.Factory(s.sutConfig("", Seam{}, nil))
	if err != nil {
		t.Fatalf("build SUT: %v", err)
	}
	s.SUT = sut
	s.suts = append(s.suts, sut)
	t.Cleanup(s.cleanup)
	if opts.WorkflowWebhook {
		s.WorkflowWebhookURL = g.NewWorkflowWebhook()
		s.EnableWorkflow(s.WorkflowWebhookURL)
	}
	if !opts.NoStart {
		s.StartSUT()
	}
	return s
}

func (opts *Options) setClock() {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Graph.Now == nil {
		opts.Graph.Now = opts.Now
	}
	if opts.After == nil {
		opts.After = time.After
	}
}

func (s *Scenario) sutConfig(peer string, seam Seam, args []string) SUTConfig {
	return SUTConfig{Env: s.Env, Graph: s.Graph, Model: s.Model, Interval: s.Opts.Interval,
		Seam: s.Opts.Seam.With(seam), Args: append(append([]string(nil), s.Opts.Args...), args...),
		UserEnv: s.Opts.UserEnv, Peer: peer, Logf: s.T.Logf, Now: s.Opts.Now}
}

// EnableWorkflow configures the owner's Workflow webhook the way a user
// does: `pih teams workflow enable --webhook-url-file <file>`.
func (s *Scenario) EnableWorkflow(url string) {
	s.T.Helper()
	secret := filepath.Join(s.Env.Root, "workflow-webhook-url")
	if err := os.WriteFile(secret, []byte(url+"\n"), 0o600); err != nil {
		s.T.Fatalf("write webhook url file: %v", err)
	}
	if _, code := s.RunCLI(40*time.Second, "teams", "workflow", "enable", "--webhook-url-file", secret); code != 0 {
		s.T.Fatalf("pih teams workflow enable exited %d", code)
	}
}

func (s *Scenario) cleanup() {
	defer s.cancel()
	s.teardown()
}

// StartSUT starts the SUT and fails the test if that is impossible.
func (s *Scenario) StartSUT() {
	s.T.Helper()
	if err := s.SUT.Start(s.ctx); err != nil {
		s.T.Fatalf("SUT start: %v\n%s", err, s.OutputTail(4000))
	}
}

// StopSUT stops gracefully.
func (s *Scenario) StopSUT() {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	if err := s.SUT.Stop(ctx); err != nil {
		s.dumpGoroutines("SUT stop failed")
		s.T.Fatalf("SUT stop: %v", err)
	}
}

// CrashSUT stops abruptly.
func (s *Scenario) CrashSUT() {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	if err := s.SUT.Crash(ctx); err != nil {
		s.dumpGoroutines("SUT crash failed")
		s.T.Fatalf("SUT crash: %v", err)
	}
}

// Note adds free-form context to the verdict.
func (s *Scenario) Note(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.notes = append(s.notes, msg)
	s.T.Logf("note: %s", msg)
}

// Check records an assertion. A failing check fails the test (without
// stopping it) so the remaining observations are still collected.
func (s *Scenario) Check(name string, pass bool, expected, observed string, evidence ...string) bool {
	s.T.Helper()
	s.checks = append(s.checks, Check{Name: name, Pass: pass, Expected: expected, Observed: observed, Evidence: evidence})
	if pass {
		s.T.Logf("CHECK PASS %s: %s", name, observed)
	} else {
		s.T.Errorf("CHECK FAIL %s: expected %s; observed %s\n%s", name, expected, observed, strings.Join(evidence, "\n"))
	}
	return pass
}

const observationInterval = 50 * time.Millisecond

func (s *Scenario) now() time.Time {
	if s.Opts.Now != nil {
		return s.Opts.Now()
	}
	return time.Now()
}

func (s *Scenario) wait(d time.Duration) bool {
	after := s.Opts.After
	if after == nil {
		after = time.After
	}
	if s.ctx == nil {
		<-after(d)
		return true
	}
	select {
	case <-s.ctx.Done():
		return false
	case <-after(d):
		return true
	}
}

func (s *Scenario) inputsIdle() bool {
	return s.Graph.InFlight() == 0 && (s.Model == nil || s.Model.InFlight() == 0)
}

// WaitFor polls cond until it reports true, the timeout passes, or the
// scenario budget is exhausted. On timeout it records a failed check named
// "wait: <desc>", dumps goroutines once and returns false.
func (s *Scenario) WaitFor(desc string, timeout time.Duration, cond func() (bool, string)) bool {
	s.T.Helper()
	deadline := s.now().Add(timeout)
	if deadline.After(s.budget) {
		deadline = s.budget
	}
	last := ""
	for {
		ok, state := cond()
		last = state
		if ok {
			return true
		}
		if !s.now().Before(deadline) {
			break
		}
		if s.SUT != nil && !s.SUT.Running() && s.SUT.ExitErr() != nil {
			last += fmt.Sprintf(" (SUT exited: %v)", s.SUT.ExitErr())
			break
		}
		if !s.wait(observationInterval) {
			break
		}
	}
	s.dumpGoroutines("timeout waiting for " + desc)
	s.Check("wait: "+desc, false, "condition within "+timeout.String(), "timed out; last state: "+last, s.RequestTail(25)...)
	return false
}

// Poll is WaitFor without recording anything on timeout: it reports whether
// cond became true within timeout (bounded by the scenario budget).
func (s *Scenario) Poll(timeout time.Duration, cond func() bool) bool {
	deadline := s.now().Add(timeout)
	if deadline.After(s.budget) {
		deadline = s.budget
	}
	for {
		if cond() {
			return true
		}
		if !s.now().Before(deadline) {
			return false
		}
		if !s.wait(observationInterval) {
			break
		}
	}
	return false
}

// Require is WaitFor that aborts the scenario (after emitting the verdict)
// when the condition is not met.
func (s *Scenario) Require(desc string, timeout time.Duration, cond func() (bool, string)) {
	s.T.Helper()
	if !s.WaitFor(desc, timeout, cond) {
		s.Finish()
		s.T.FailNow()
	}
}

// Settle waits until the SUT has made no Graph write for quiet and no
// model request runs, bounded by max; it reports whether that happened. It is
// used before "exactly once" assertions so late duplicates get a chance to
// appear.
func (s *Scenario) Settle(quiet, max time.Duration) bool {
	deadline := s.now().Add(max)
	if deadline.After(s.budget) {
		deadline = s.budget
	}
	for s.now().Before(deadline) {
		writes := s.Graph.Requests(fakegraph.RequestFilter{})
		var last time.Time
		for _, r := range writes {
			if r.Method != "GET" && r.Host == "graph.microsoft.com" {
				last = r.At
			}
		}
		if s.now().Sub(last) >= quiet && s.inputsIdle() {
			return true
		}
		if !s.wait(observationInterval) {
			break
		}
	}
	return false
}

// Finish marks the end of the scenario body. The verdict (checks,
// invariants, golden) is emitted at teardown, after the invariants ran; it
// is safe to call Finish more than once.
func (s *Scenario) Finish() {}

// emitVerdict writes the structured verdict (once).
func (s *Scenario) emitVerdict(inv map[string]string, golden string, cpu time.Duration, instances []InstanceRecord) Verdict {
	s.mu.Lock()
	if s.verdict != nil {
		v := *s.verdict
		s.mu.Unlock()
		return v
	}
	s.mu.Unlock()
	v := Verdict{
		Scenario:            s.ID,
		Guarantees:          s.Opts.Guarantees,
		Title:               s.Opts.Title,
		SUT:                 s.SUT.Name(),
		Seconds:             s.now().Sub(s.started).Seconds(),
		Checks:              s.checks,
		Notes:               s.notes,
		Requests:            len(s.Graph.Requests(fakegraph.RequestFilter{})),
		Routes:              s.RequestsSummary(fakegraph.RequestFilter{}),
		Invariants:          inv,
		Golden:              golden,
		CPUSeconds:          cpu.Seconds(),
		CPUScale:            s.Opts.CPUScale,
		ReferenceCPUSeconds: cpu.Seconds() / s.Opts.CPUScale,
	}
	for _, in := range instances {
		v.InstanceCPU = append(v.InstanceCPU, instanceCPU{Tag: in.Tag, Seconds: in.CPU.Seconds()})
	}
	v.Pass = !s.T.Failed()
	seen := map[string]int{}
	var order []string
	for _, viol := range s.Graph.Violations() {
		k := viol.Key()
		if seen[k] == 0 {
			order = append(order, k)
		}
		seen[k]++
	}
	for _, k := range order {
		v.Violations = append(v.Violations, fmt.Sprintf("%s (x%d)", k, seen[k]))
	}
	for _, b := range s.Graph.Blocked() {
		v.Blocked = append(v.Blocked, b.URL)
	}
	if !v.Pass {
		v.OutputTail = s.OutputTail(3000)
	}
	if s.dumped {
		v.Notes = append(v.Notes, "goroutine dump emitted in test log")
	}
	data, _ := json.Marshal(v)
	s.T.Logf("E2E-VERDICT %s", data)
	if dir := os.Getenv("E2E_REPORT_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, sanitize(s.ID)+".json"), data, 0o644)
	}
	s.mu.Lock()
	s.verdict = &v
	s.mu.Unlock()
	return v
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return '_'
	}, s)
}

func (s *Scenario) OutputTail(n int) string {
	out := s.SUT.Output()
	if len(out) > n {
		return "…" + out[len(out)-n:]
	}
	return out
}

// RequestTail returns the last n recorded requests as strings.
func (s *Scenario) RequestTail(n int) []string {
	reqs := s.Graph.Requests(fakegraph.RequestFilter{})
	if len(reqs) > n {
		reqs = reqs[len(reqs)-n:]
	}
	out := make([]string, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, r.String())
	}
	return out
}

func (s *Scenario) dumpGoroutines(reason string) {
	if s.dumped {
		return
	}
	s.dumped = true
	buf := make([]byte, 8<<20)
	n := runtime.Stack(buf, true)
	stacks := strings.Split(string(buf[:n]), "\n\n")
	var keep []string
	for _, st := range stacks {
		if strings.Contains(st, "pi-helper/e2e/") {
			keep = append(keep, st)
		}
	}
	dump := strings.Join(keep, "\n\n")
	if len(dump) > 60000 {
		dump = dump[:60000] + "\n…(truncated)"
	}
	s.T.Logf("GOROUTINE DUMP (%s): %d goroutines total, %d relevant\n%s", reason, len(stacks), len(keep), dump)
	s.T.Logf("SUT OUTPUT TAIL:\n%s", s.OutputTail(6000))
	// A subprocess SUT can dump its own goroutines, but that ends it, so
	// only on request (E2E_SUT_STACKS=1) while debugging a hang.
	if d, ok := s.SUT.(interface {
		DumpStacks(context.Context) string
	}); ok && os.Getenv("E2E_SUT_STACKS") == "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		out := d.DumpStacks(ctx)
		cancel()
		var keep []string
		for _, st := range strings.Split(out, "\n\n") {
			if strings.Contains(st, "pi-helper/internal/") {
				keep = append(keep, st)
			}
		}
		dump := strings.Join(keep, "\n\n")
		if len(dump) > 120000 {
			dump = dump[:120000] + "\n…(truncated)"
		}
		s.T.Logf("SUT GOROUTINE DUMP (SIGQUIT; the SUT is gone now):\n%s", dump)
	}
}

// ---------------------------------------------------------------------------
// Observations (black box only: fake Teams, fake model, SUT output)

// ControlChatTopicMarker identifies the control chat by its visible title.
const ControlChatTopicMarker = "Pi Control"

// FindChat returns the first chat whose topic contains sub.
func (s *Scenario) FindChat(sub string) (fakegraph.ChatInfo, bool) {
	for _, c := range s.Graph.Chats() {
		if strings.Contains(c.Topic, sub) {
			return c, true
		}
	}
	return fakegraph.ChatInfo{}, false
}

// WaitControlChat waits for the control chat to exist and returns it.
func (s *Scenario) WaitControlChat(timeout time.Duration) fakegraph.ChatInfo {
	s.T.Helper()
	var chat fakegraph.ChatInfo
	s.Require("control chat created", timeout, func() (bool, string) {
		c, ok := s.FindChat(ControlChatTopicMarker)
		chat = c
		return ok, fmt.Sprintf("%d chats", len(s.Graph.Chats()))
	})
	return chat
}

// SUTMessages returns messages the SUT posted into chatID.
func (s *Scenario) SUTMessages(chatID string) []fakegraph.Message {
	var out []fakegraph.Message
	for _, m := range s.Graph.Messages(chatID) {
		if m.Origin == fakegraph.OriginSUT {
			out = append(out, m)
		}
	}
	return out
}

// SUTMessagesContaining returns SUT messages in chatID whose plain text
// contains sub. chatID "" searches every chat.
func (s *Scenario) SUTMessagesContaining(chatID, sub string) []fakegraph.Message {
	var msgs []fakegraph.Message
	if chatID == "" {
		msgs = s.Graph.AllMessages()
	} else {
		msgs = s.Graph.Messages(chatID)
	}
	var out []fakegraph.Message
	sub = NormalizeSpace(sub)
	for _, m := range msgs {
		if m.Origin == fakegraph.OriginSUT && strings.Contains(NormalizeSpace(m.PlainText()), sub) {
			out = append(out, m)
		}
	}
	return out
}

// NormalizeSpace collapses all whitespace runs to one space so assertions do
// not depend on how the SUT breaks lines in HTML.
func NormalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// WaitPolled waits until the SUT listed chatID's messages after request
// sequence since. It returns the sequence of that poll.
func (s *Scenario) WaitPolled(chatID string, since int64, timeout time.Duration) (int64, bool) {
	s.T.Helper()
	var seq int64
	ok := s.WaitFor("SUT polls chat "+short(chatID), timeout, func() (bool, string) {
		reqs := s.Graph.Requests(fakegraph.RequestFilter{Route: "GET /chats/{chat}/messages", ChatID: chatID, Since: since, OnlyOK: true})
		if len(reqs) > 0 {
			seq = reqs[0].Seq
			return true, ""
		}
		return false, "no successful list of that chat yet"
	})
	return seq, ok
}

// WaitSUTMessage waits for a SUT message in chatID containing sub.
func (s *Scenario) WaitSUTMessage(chatID, sub string, timeout time.Duration) (fakegraph.Message, bool) {
	s.T.Helper()
	var found fakegraph.Message
	ok := s.WaitFor(fmt.Sprintf("SUT message containing %q in %s", sub, short(chatID)), timeout, func() (bool, string) {
		msgs := s.SUTMessagesContaining(chatID, sub)
		if len(msgs) > 0 {
			found = msgs[0]
			return true, ""
		}
		return false, fmt.Sprintf("%d SUT messages in chat", len(s.SUTMessages(chatID)))
	})
	return found, ok
}

func (s *Scenario) Transcript(chatID string, maxLines int) []string {
	msgs := s.Graph.Messages(chatID)
	var out []string
	for _, m := range msgs {
		text := strings.Join(strings.Fields(m.PlainText()), " ")
		if len(text) > 160 {
			text = text[:160] + "…"
		}
		out = append(out, fmt.Sprintf("[%s %s %s] %s", m.ID, m.Created.Format("15:04:05.000"), m.Origin, text))
	}
	if maxLines > 0 && len(out) > maxLines {
		out = append([]string{fmt.Sprintf("…%d earlier", len(out)-maxLines)}, out[len(out)-maxLines:]...)
	}
	return out
}

// RequestsSummary groups requests by route and status.
func (s *Scenario) RequestsSummary(f fakegraph.RequestFilter) []string {
	counts := map[string]int{}
	for _, r := range s.Graph.Requests(f) {
		key := fmt.Sprintf("%s -> %d", r.Route, r.Status)
		if r.Route == "" {
			key = fmt.Sprintf("%s %s -> %d", r.Method, r.Path, r.Status)
		}
		if r.Fault != "" {
			key += " [" + r.Fault + "]"
		}
		counts[key]++
	}
	var out []string
	for k, n := range counts {
		out = append(out, fmt.Sprintf("%5d  %s", n, k))
	}
	sort.Strings(out)
	return out
}

// Token returns a unique token for embedding in a message. Tokens are
// numbered per scenario, so they are the same in every run (and in the
// golden).
func (s *Scenario) Token(label string) string {
	s.mu.Lock()
	s.tokens++
	n := s.tokens
	s.mu.Unlock()
	return fmt.Sprintf("E2E-%s-%s-%d", sanitize(strings.ReplaceAll(s.ID, "-", "")), label, n)
}

func short(id string) string {
	if len(id) > 24 {
		return id[:24] + "…"
	}
	return id
}
