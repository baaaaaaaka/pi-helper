//go:build pih_daemon_integration

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const daemonTestTimeout = 45 * time.Second

func TestDaemonRealPiCrashRecovery(t *testing.T) {
	graph, model, env, sut := daemonFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), daemonTestTimeout)
	defer cancel()
	testOK(t, sut.Start(ctx))
	var control string
	waitDaemon(t, ctx, sut, "control chat bootstrap", func() bool {
		for _, chat := range graph.Chats() {
			if strings.Contains(chat.Topic, "Pi Control") && chat.Messages != 0 {
				control = chat.ID
				return true
			}
		}
		return false
	})
	_, err := graph.PostAsUser(control, "new "+env.WorkRoot)
	testOK(t, err)
	var work string
	waitDaemon(t, ctx, sut, "new work chat", func() bool {
		for _, chat := range graph.Chats() {
			if chat.ID != control && chat.Messages != 0 {
				work = chat.ID
				return true
			}
		}
		return false
	})
	graph.AddFault(fakegraph.Fault{Kind: fakegraph.FaultAcceptedHold, ChatID: work, Times: 1,
		Match: func(req fakegraph.Request) bool { return strings.Contains(req.Body, "first Pi final") }})
	testOK(t, model.Enqueue(fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text("first Pi final")}}))
	_, err = graph.PostAsUser(work, "This is the first prompt.")
	testOK(t, err)
	waitDaemon(t, ctx, sut, "Graph accepted final before the client received a response", func() bool {
		return firstFinalAccepted(graph, work)
	})
	testOK(t, sut.Crash(ctx))
	testOK(t, sut.Start(ctx))
	testOK(t, model.Enqueue(fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text("recovered Pi final")}}))
	_, err = graph.PostAsUser(work, "This is the prompt after restart.")
	testOK(t, err)
	waitDaemon(t, ctx, sut, "final on recovered work chat", func() bool { return daemonFinals(graph, work, "recovered Pi final") == 1 })
	if len(graph.Chats()) != 2 || daemonFinals(graph, work, "first Pi final") != 1 {
		t.Fatalf("restart created an extra chat or repeated the first final: %v", graph.Chats())
	}
	if req, ok := model.WaitRequest(ctx, 2); !ok || !strings.Contains(req.Body, "This is the first prompt.") {
		t.Fatal("the same Pi session history did not reach the model after restart")
	}
}

func daemonFixture(t *testing.T) (*fakegraph.Server, *fakemodel.Server, *harness.Env, *harness.ProcessSUT) {
	t.Helper()
	binary, pi := os.Getenv("PIH_M24_BINARY"), os.Getenv("PIH_PI_ENTRY")
	if binary == "" || pi == "" || os.Getenv("PIH_M24_CONTAINER") != "1" {
		t.Fatal("set PIH_M24_BINARY and PIH_PI_ENTRY inside the offline disposable container")
	}
	graph := fakegraph.New(fakegraph.Options{})
	t.Cleanup(graph.Close)
	model := fakemodel.New()
	t.Cleanup(model.Close)
	env := harness.NewEnv(t, graph)
	rundir, err := os.MkdirTemp("", "p24-")
	testOK(t, err)
	t.Cleanup(func() { testOK(t, os.RemoveAll(rundir)) })
	env.Vars["XDG_RUNTIME_DIR"] = rundir
	writePiSettings(t, env.PiHome, model.URL())
	cfg := harness.SUTConfig{Env: env, Graph: graph, Model: model, Interval: 100 * time.Millisecond,
		Seam:    harness.Seam{Knobs: map[string]string{"Takeover": "3s"}},
		UserEnv: map[string]string{"PIH_PI_ENTRY": pi, "PIH_HOST_ENTRY": os.Getenv("PIH_HOST_ENTRY"), "PI_OFFLINE": "1"}}
	sut := harness.NewProcessSUT(cfg, harness.ProcessSpec{Name: "pih", Binary: binary,
		Args: []string{"daemon", "run"}, Env: cfg.ProcessEnv})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonTestTimeout)
		defer cancel()
		if err := sut.Stop(ctx); err != nil {
			t.Errorf("daemon shutdown: %v\n%s", err, sut.Output())
		}
	})
	return graph, model, env, sut
}

func writePiSettings(t *testing.T, dir, url string) {
	t.Helper()
	models := fmt.Sprintf(`{"providers":{"fake":{"baseUrl":%q,"api":"openai-completions","apiKey":"fixture","models":[{"id":"probe","name":"Probe","reasoning":true,"input":["text","image"]}]}}}`, url)
	settings := `{"defaultProvider":"fake","defaultModel":"probe","defaultThinkingLevel":"low","retry":{"enabled":false},"tuiMode":"fullscreen"}`
	for name, content := range map[string]string{"models.json": models, "settings.json": settings} {
		testOK(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0600))
	}
}

func waitDaemon(t *testing.T, ctx context.Context, sut *harness.ProcessSUT, event string, ready func() bool) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v\n%s", event, ctx.Err(), sut.Output())
		case <-tick.C:
			if !sut.Running() {
				t.Fatalf("daemon exited during %s: %v\n%s", event, sut.ExitErr(), sut.Output())
			}
		}
	}
}

func firstFinalAccepted(graph *fakegraph.Server, chat string) bool {
	for _, req := range graph.Requests(fakegraph.RequestFilter{ChatID: chat}) {
		if req.Outcome == "held" && req.Status >= 200 && req.Status < 300 {
			return daemonFinals(graph, chat, "first Pi final") == 1
		}
	}
	return false
}

func daemonFinals(graph *fakegraph.Server, chat, text string) int {
	count := 0
	for _, message := range graph.Messages(chat) {
		if message.Origin == fakegraph.OriginSUT && strings.Contains(message.PlainText(), text) {
			count++
		}
	}
	return count
}

func TestDaemonLocalWithoutTeams(t *testing.T) {
	graph, model, env, sut := daemonFixture(t)
	for key := range env.Vars {
		if strings.HasPrefix(key, "PIH_TEAMS_") {
			delete(env.Vars, key)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), daemonTestTimeout)
	defer cancel()
	testOK(t, sut.Start(ctx))
	dir := filepath.Join(env.Vars["XDG_RUNTIME_DIR"], "pih")
	waitDaemon(t, ctx, sut, "local state", func() bool {
		s, err := ReadSnapshot(LocalSnapshotPath(dir))
		return err == nil && s.Mode == LocalOnly
	})
	testOK(t, syscall.Kill(sut.PID(), syscall.SIGUSR1))
	waitDaemon(t, ctx, sut, "goroutine dump", func() bool {
		dump, err := os.ReadFile(filepath.Join(dir, stackDumpName))
		return err == nil && strings.Contains(string(dump), "goroutine ")
	})
	path := filepath.Join(env.SessionsDir, "local.jsonl")
	header := fmt.Sprintf(`{"type":"session","version":3,"id":"585e674f-2956-4363-a23d-3cd408c28d5a","timestamp":"2025-01-01T00:00:00.000Z","cwd":%q}`, env.WorkRoot)
	testOK(t, os.WriteFile(path, []byte(header+"\n"), 0600))
	testOK(t, model.Enqueue(fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text("local Pi final")}}))
	runLocalPrompt(t, ctx, dir, path)
	if len(graph.Requests(fakegraph.RequestFilter{})) != 0 {
		t.Fatal("local-only daemon contacted Teams")
	}
}

func runLocalPrompt(t *testing.T, ctx context.Context, dir, path string) {
	t.Helper()
	size := attach.Size{Columns: 100, Rows: 26}
	console, err := vtclient.New(size)
	testOK(t, err)
	link, err := OpenTerminal(ctx, dir, path, size)
	testOK(t, err)
	defer func() { testOK(t, link.Close()) }()
	result := make(chan error, 1)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		_, err := link.Relay(ctx, console, console.Resizes())
		result <- err
	}()
	testOK(t, console.Send(ctx, []byte("This is a local prompt.\r")))
	for {
		if strings.Contains(strings.Join(console.Snapshot().Lines, "\n"), "local Pi final") {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for local final: %v", ctx.Err())
		case err := <-result:
			t.Fatalf("terminal detached before final: %v", err)
		case <-console.Updates():
		}
	}
}
