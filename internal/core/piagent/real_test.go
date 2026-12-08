package piagent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

type runResult struct {
	out engine.TurnOutcome
	err error
}

func startRun(t *testing.T, a *Adapter, req engine.TurnRequest, hooks engine.TurnHooks) <-chan runResult {
	t.Helper()
	result := make(chan runResult, 1)
	go func() {
		out, err := a.Run(t.Context(), req, hooks)
		result <- runResult{out, err}
	}()
	return result
}

func checkResult(t *testing.T, ch <-chan runResult, status, final string) engine.TurnOutcome {
	t.Helper()
	result := <-ch
	if result.err != nil || result.out.Status != status || result.out.Final != final {
		t.Fatalf("Run = %+v, %v", result.out, result.err)
	}
	return result.out
}

func TestRealPiRunLookupAndFork(t *testing.T) {
	f := realFixture(t)
	if err := os.WriteFile(filepath.Join(f.cwd, "read.txt"), []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	barrier := fakemodel.NewBarrier()
	f.reply(t, barrier, fakemodel.ToolCall{Name: "read", Arguments: `{"path":"read.txt"}`})
	f.reply(t, fakemodel.Text("answer through boundary"))
	threads := make(chan string, 1)
	first := startRun(t, f.agent, engine.TurnRequest{ConvID: 1, TurnKey: "first", Cwd: f.cwd, Text: "read fixture"}, engine.TurnHooks{
		ThreadStarted: func(thread string) error { threads <- thread; return nil },
	})
	thread := awaitThread(t, threads, first)
	if !barrier.Wait(t.Context()) {
		t.Fatal("model did not reach the tool boundary")
	}
	ready := make(chan struct{})
	second := startRun(t, f.agent, engine.TurnRequest{ConvID: 2, TurnKey: "injected", ThreadID: thread, Cwd: f.cwd, Text: "include injected text"},
		engine.TurnHooks{Ready: func() { close(ready) }})
	select {
	case <-ready:
	case result := <-second:
		t.Fatalf("injection ended before admission: %+v", result)
	}
	barrier.Release()
	checkResult(t, first, engine.StatusCompleted, "answer through boundary")
	secondOut := checkResult(t, second, engine.StatusCompleted, "answer through boundary")
	req, ok := f.model.WaitRequest(t.Context(), 2)
	if !ok || !strings.Contains(string(req.Body), "include injected text") {
		t.Fatal("injected input was not on the second model request")
	}
	out, found, err := f.agent.Lookup(t.Context(), 1, thread, "injected")
	if err != nil || !found || out != secondOut || out.CodexTurnID != "first" {
		t.Fatalf("Lookup = %+v %v %v", out, found, err)
	}
	checkFork(t, f, thread)
}

func checkFork(t *testing.T, f realEnv, thread string) {
	t.Helper()
	fork, err := f.agent.Fork(t.Context(), 1, thread, "first", f.cwd)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := ParseThreadID(thread)
	if err != nil {
		t.Fatal(err)
	}
	child, err := os.ReadFile(fork.Path)
	if err != nil {
		t.Fatal(err)
	}
	if fork.ThreadID == thread || !strings.Contains(string(child), parent.Path) ||
		!strings.Contains(string(child), "answer through boundary") {
		t.Fatalf("invalid fork %v: %s", fork, child)
	}
	f.reply(t, fakemodel.Text("child answer"))
	childResult := startRun(t, f.agent, engine.TurnRequest{ConvID: 3, TurnKey: "child-turn", ThreadID: fork.ThreadID, Cwd: f.cwd, Text: "continue child"}, engine.TurnHooks{})
	checkResult(t, childResult, engine.StatusCompleted, "child answer")
	data, err := os.ReadFile(parent.Path)
	if err != nil || strings.Contains(string(data), "child answer") {
		t.Fatalf("parent changed with child: %v", err)
	}
}

func TestRealPiInterruptAndCrash(t *testing.T) {
	for _, name := range []string{"interrupt", "crash"} {
		t.Run(name, func(t *testing.T) {
			f := realFixture(t)
			barrier := fakemodel.NewBarrier()
			f.reply(t, barrier, fakemodel.Text("must not be final"))
			threads := make(chan string, 1)
			result := startRun(t, f.agent, engine.TurnRequest{ConvID: 1, TurnKey: "all", Cwd: f.cwd, Text: "pause"},
				engine.TurnHooks{ThreadStarted: func(thread string) error { threads <- thread; return nil }})
			thread := awaitThread(t, threads, result)
			if !barrier.Wait(t.Context()) {
				t.Fatal("model did not pause")
			}
			if name == "interrupt" {
				if err := f.agent.Interrupt(t.Context(), 1); err != nil {
					t.Fatal(err)
				}
				checkResult(t, result, engine.StatusInterrupted, "")
				return
			}
			f.hosts.Kill(1)
			if got := <-result; !errors.Is(got.err, engine.ErrUnknownOutcome) {
				t.Fatalf("crash outcome = %+v, %v", got.out, got.err)
			}
			out, found, err := f.agent.Lookup(t.Context(), 1, thread, "all")
			if err != nil || !found || out.Status != engine.StatusInProgress || !out.Unconfirmed {
				t.Fatalf("crash lookup = %+v %v %v", out, found, err)
			}
		})
	}
}

func TestRealPiModels(t *testing.T) {
	f := realFixture(t)
	checkRealPiModel(t, f.agent, "low")
	settings := filepath.Join(f.hosts.dir, "settings.json")
	body := []byte(`{"defaultProvider":"fake","defaultModel":"probe","defaultThinkingLevel":"high"}`)
	if err := os.WriteFile(settings, body, 0600); err != nil {
		t.Fatal(err)
	}
	checkRealPiModel(t, f.agent, "high")
}

func checkRealPiModel(t *testing.T, a *Adapter, effort string) {
	t.Helper()
	models, err := a.Models(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range models {
		if model.ID == "fake/probe" && model.Default && model.Effort == effort && len(model.Efforts) > 1 {
			return
		}
	}
	t.Fatalf("fake/probe did not report default effort %s: %+v", effort, models)
}

func BenchmarkPiModelDiscovery(b *testing.B) {
	f := realFixture(b)
	b.Run("fresh process", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			a := New(f.agent.cfg)
			_, err := a.Models(b.Context())
			a.Close()
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("reused process", func(b *testing.B) {
		if _, err := f.agent.models.list(b.Context(), f.agent.cfg.Pi); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			if _, err := f.agent.models.list(b.Context(), f.agent.cfg.Pi); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func awaitThread(t *testing.T, threads <-chan string, result <-chan runResult) string {
	t.Helper()
	select {
	case thread := <-threads:
		return thread
	case got := <-result:
		t.Fatalf("Run ended before binding: %+v", got)
		return ""
	}
}

func TestRealPiInterruptInjectedInput(t *testing.T) {
	f := realFixture(t)
	if err := os.WriteFile(filepath.Join(f.cwd, "read.txt"), []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	firstBarrier, secondBarrier := fakemodel.NewBarrier(), fakemodel.NewBarrier()
	f.reply(t, firstBarrier, fakemodel.ToolCall{Name: "read", Arguments: "{\"path\":\"read.txt\"}"})
	f.reply(t, secondBarrier, fakemodel.Text("too late"))
	threads := make(chan string, 1)
	first := startRun(t, f.agent, engine.TurnRequest{ConvID: 1, TurnKey: "native", Cwd: f.cwd, Text: "read"},
		engine.TurnHooks{ThreadStarted: func(id string) error { threads <- id; return nil }})
	thread := awaitThread(t, threads, first)
	if !firstBarrier.Wait(t.Context()) {
		t.Fatal("native run did not start")
	}
	admitted := make(chan struct{})
	injected := startRun(t, f.agent, engine.TurnRequest{ConvID: 2, TurnKey: "injected", ThreadID: thread, Text: "also check"},
		engine.TurnHooks{Ready: func() { close(admitted) }})
	select {
	case <-admitted:
	case result := <-injected:
		t.Fatalf("injection ended before admission: %+v", result)
	}
	firstBarrier.Release()
	if !secondBarrier.Wait(t.Context()) {
		t.Fatal("injected input did not reach the next model request")
	}
	if err := f.agent.Interrupt(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	checkResult(t, first, engine.StatusInterrupted, "")
	checkResult(t, injected, engine.StatusInterrupted, "")
}

func TestRealPiDuplicateRemainsUncertain(t *testing.T) {
	f := realFixture(t)
	f.reply(t, fakemodel.Text("first reply"))
	var thread string
	req := engine.TurnRequest{ConvID: 1, TurnKey: "same-key", Cwd: f.cwd, Text: "first input"}
	out, err := f.agent.Run(t.Context(), req, engine.TurnHooks{
		ThreadStarted: func(id string) error { thread = id; return nil },
	})
	if err != nil || out.Status != engine.StatusCompleted || thread == "" {
		t.Fatalf("first run = %+v, %v; thread = %q", out, err, thread)
	}
	req.ThreadID = thread
	out, err = f.agent.Run(t.Context(), req, engine.TurnHooks{})
	if !errors.Is(err, engine.ErrUnknownOutcome) || out.NotStarted {
		t.Fatalf("duplicate run = %+v, %v", out, err)
	}
	if calls := len(f.model.RequestTimes()); calls != 1 {
		t.Fatalf("duplicate reached the model: %d calls", calls)
	}
}
