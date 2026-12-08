//go:build pih_host_integration && linux

package hostctl

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const probeExtension = `
export default function (pi) {
  pi.on("session_start", (_event, ctx) => ctx.ui.setWidget("m09b", ["M09B-READY"]));
  pi.registerCommand("m09b-branch", {
    handler: async (_args, ctx) => {
      const first = ctx.sessionManager.getEntries().find(e => e.type === "message" && e.message.role === "assistant");
      const result = await ctx.navigateTree(first.id, { summarize: false });
      if (result.cancelled) throw new Error("branch selection cancelled");
      ctx.ui.setWidget("m09b", ["M09B-BRANCH"]);
    },
  });
  pi.registerCommand("m09b-question", {
    handler: async (_args, ctx) => {
      const answer = await ctx.ui.input("M09B-QUESTION");
      ctx.ui.setWidget("answer", ["M09B-ANSWER:" + answer]);
    },
  });
}
`

func TestProcessReapRestoresDraftAndBranch(t *testing.T) {
	f := realHost(t, reply("first-answer"), reply("second-answer"), reply("restored-answer"))
	on := f.attach(t)
	on.send(t, "first-prompt\r")
	on.screen(t, "first-answer")
	on.send(t, "second-prompt\r")
	on.screen(t, "second-answer")
	on.send(t, "/m09b-branch\r")
	on.screen(t, "M09B-BRANCH")
	on.send(t, "preserve-this-draft")
	on.screen(t, "preserve-this-draft")
	on.detach(t)
	host := f.host(t)
	f.advance(t, host, IdleTimeout-time.Nanosecond)
	f.reap(t, 0)
	f.now.Add(1)
	began := time.Now()
	f.reap(t, 1)
	t.Logf("checkpoint and exit: %v", time.Since(began))
	if err := host.Err(); err != nil {
		t.Fatal(err)
	}
	began = time.Now()
	restored := f.attach(t)
	restored.screen(t, "preserve-this-draft")
	t.Logf("restore and first frame: %v", time.Since(began))
	restored.send(t, "\r")
	restored.screen(t, "restored-answer")
	req, ok := f.model.WaitRequest(t.Context(), 3)
	if !ok || !strings.Contains(req.Body, "first-prompt") || !strings.Contains(req.Body, "preserve-this-draft") ||
		strings.Contains(req.Body, "second-prompt") {
		t.Fatalf("restored model context: %+v", req)
	}
}

func TestProcessRestoresDraftBeforeFirstPrompt(t *testing.T) {
	f := realHost(t, reply("unpublished-answer"))
	on := f.attach(t)
	on.send(t, "/name pending-name\r")
	on.send(t, "unpublished-draft")
	on.screen(t, "unpublished-draft")
	on.detach(t)
	host := f.host(t)
	id := sessionIdentity(t, host)
	if _, err := os.Stat(host.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unpublished session file: %v", err)
	}
	f.advance(t, host, IdleTimeout)
	f.reap(t, 1)
	restored := f.attach(t)
	restored.screen(t, "unpublished-draft")
	if got := sessionIdentity(t, f.host(t)); got != id {
		t.Fatalf("session identity changed from %+v to %+v", id, got)
	}
	restored.send(t, "\r")
	restored.screen(t, "unpublished-answer")
	transcript, err := os.ReadFile(host.path)
	must(t, err)
	if !strings.Contains(string(transcript), "pending-name") {
		t.Fatal("unpublished session metadata did not survive")
	}
}

func sessionIdentity(t *testing.T, h *processHost) target {
	t.Helper()
	var identity target
	must(t, withControl(t.Context(), h.endpoint, func(_ *controlClient, got target) error {
		identity = got
		return nil
	}))
	return identity
}

func TestProcessVetoesTokenAfterInput(t *testing.T) {
	gate := fakemodel.NewBarrier()
	t.Cleanup(gate.Release)
	f := realHost(t, fakemodel.Reply{Steps: []fakemodel.Step{gate, fakemodel.Text("released-answer")}})
	on := f.attach(t)
	on.detach(t)
	host := f.host(t)
	must(t, host.refresh(t.Context()))
	initial := host.Activity()
	if initial.busy() {
		t.Fatalf("idle host: %+v", initial)
	}
	must(t, f.pool.Deliver(t.Context(), "session", Delivery{InputID: "race", Text: "racing input"}))
	if !gate.Wait(t.Context()) {
		t.Fatal("input never reached the model")
	}
	if err := host.StopIfIdle(t.Context(), initial); !errors.Is(err, ErrInUse) {
		t.Fatalf("save with stale token: %v", err)
	}
	gate.Release()
	reattached := f.attach(t)
	reattached.screen(t, "released-answer")
	reattached.detach(t)
	if err := host.StopIfIdle(t.Context(), initial); !errors.Is(err, ErrInUse) {
		t.Fatalf("save after input settled: %v", err)
	}
}

func TestProcessDoesNotReapUnansweredQuestion(t *testing.T) {
	f := realHost(t)
	on := f.attach(t)
	on.send(t, "/m09b-question\r")
	on.screen(t, "M09B-QUESTION")
	on.detach(t)
	host := f.host(t)
	f.advance(t, host, IdleTimeout)
	if !host.Activity().Question {
		t.Fatalf("question not reported: %+v", host.Activity())
	}
	f.reap(t, 0)
	on = f.attach(t)
	on.send(t, "answered\r")
	on.screen(t, "M09B-ANSWER:answered")
}

func TestProcessDoesNotReapRunningShell(t *testing.T) {
	f := realHost(t)
	path := filepath.Join(f.cwd, "gate")
	must(t, syscall.Mkfifo(path, 0o600))
	on := f.attach(t)
	on.send(t, "!sh -c 'printf M09B-SHELL; read value < gate; printf M09B-RESULT:%s \"$value\"'\r")
	on.screen(t, "M09B-SHELL")
	on.detach(t)
	host := f.host(t)
	f.advance(t, host, IdleTimeout)
	if !host.Activity().Shell {
		t.Fatalf("shell not reported: %+v", host.Activity())
	}
	f.reap(t, 0)
	writer, err := os.OpenFile(path, os.O_WRONLY, 0)
	must(t, err)
	_, err = writer.WriteString("released\n")
	must(t, errors.Join(err, writer.Close()))
	f.attach(t).screen(t, "M09B-RESULT:released")
}

func TestProcessSurvivesUnixConnectionReset(t *testing.T) {
	f := realHost(t)
	f.attach(t).detach(t)
	host := f.host(t)
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: host.endpoint.Path, Net: "unix"})
	must(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	client := controlClient{conn: conn}
	var info struct{ Target target }
	must(t, client.call(controlRequest{Type: "hello", Token: host.endpoint.Token}, &info))
	must(t, hostframe.Write(conn, controlRequest{Type: "idle_check", ID: "unread"}))
	raw, err := conn.SyscallConn()
	must(t, err)
	// Closing an AF_UNIX stream with unread peer data sends ECONNRESET on Linux.
	must(t, raw.Read(func(fd uintptr) bool {
		var b [1]byte
		_, _, err = syscall.Recvfrom(int(fd), b[:], syscall.MSG_PEEK)
		return err != syscall.EAGAIN
	}))
	must(t, err)
	must(t, conn.Close())
	f.attach(t).screen(t, "M09B-READY")
	if f.host(t) != host {
		t.Fatal("reset replaced the host")
	}
}

type realFixture struct {
	pool  *Controller
	model *fakemodel.Server
	cwd   string
	now   *atomic.Int64
}

func realHost(t *testing.T, replies ...fakemodel.Reply) realFixture {
	t.Helper()
	model := fakemodel.New(replies...)
	t.Cleanup(model.Close)
	cwd := t.TempDir()
	agent := filepath.Join(cwd, "agent")
	root := filepath.Join(agent, "sessions")
	must(t, os.MkdirAll(root, 0o700))
	must(t, os.MkdirAll(filepath.Join(cwd, ".pi", "extensions"), 0o700))
	writeFixture(t, cwd, ".pi/extensions/probe.ts", probeExtension)
	writeFixture(t, agent, "models.json", fmt.Sprintf(`{"providers":{"fake":{"baseUrl":%q,"api":"openai-completions","apiKey":"fixture","models":[{"id":"probe","name":"Probe"}]}}}`, model.URL()))
	writeFixture(t, agent, "settings.json", `{"defaultProvider":"fake","defaultModel":"probe","tuiMode":"fullscreen","retry":{"enabled":false},"enableInstallTelemetry":false}`)
	sockets, err := os.MkdirTemp("", "m09b-")
	must(t, err)
	t.Cleanup(func() { must(t, os.Remove(sockets)) })
	entry, err := filepath.Abs("../../../node/pih-host/src/main.ts")
	must(t, err)
	clock := new(atomic.Int64)
	clock.Store(time.Now().UnixNano())
	pool, err := New(Config{
		MaxHosts: 1, PeakRSS: 1, MemoryBudget: 1,
		Now: func() time.Time { return time.Unix(0, clock.Load()) },
		Process: &ProcessConfig{
			Node: "node", Entry: entry, PiEntry: os.Getenv("PIH_PI_ENTRY"), AgentDir: agent,
			SessionRoot: root, StateDir: filepath.Join(cwd, "state"), SocketDir: sockets,
			Resolve: func(context.Context, string) (LaunchTarget, error) {
				return LaunchTarget{CWD: cwd, SessionFile: filepath.Join(root, "session.jsonl")}, nil
			},
		},
		ReportCrash: func(c Crash) { t.Errorf("host crash: %+v", c) },
	})
	must(t, err)
	t.Cleanup(func() { cleanHost(t, pool) })
	return realFixture{pool: pool, model: model, cwd: cwd, now: clock}
}

func cleanHost(t *testing.T, pool *Controller) {
	for _, s := range pool.live() {
		s.mu.Lock()
		h := s.host
		if h != nil {
			h.planned = true
		}
		s.mu.Unlock()
		if h != nil {
			must(t, killProcess(h.Host.(*processHost).cmd))
			<-h.Done()
		}
	}
}

func (f realFixture) host(t *testing.T) *processHost {
	t.Helper()
	sessions := f.pool.live()
	if len(sessions) != 1 {
		t.Fatalf("live sessions: %d", len(sessions))
	}
	s := sessions[0]
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.host == nil {
		t.Fatal("host exited")
	}
	return s.host.Host.(*processHost)
}

func (f realFixture) advance(t *testing.T, host *processHost, elapsed time.Duration) {
	t.Helper()
	must(t, host.refresh(t.Context()))
	now := max(host.Activity().LastUsed.UnixNano(), f.now.Load())
	f.now.Store(now + elapsed.Nanoseconds())
}

func (f realFixture) reap(t *testing.T, want int) {
	t.Helper()
	count, err := f.pool.Reap(t.Context())
	if err != nil || count != want || f.pool.Used() != 1-want {
		t.Fatalf("reap = %d, %v, %d slots in use", count, err, f.pool.Used())
	}
}

type relayResult struct {
	reason attach.Reason
	err    error
}

type realTerminal struct {
	console *vtclient.Terminal
	done    <-chan relayResult
}

func (f realFixture) attach(t *testing.T) realTerminal {
	t.Helper()
	size := attach.Size{Columns: 100, Rows: 32}
	console, err := vtclient.New(size)
	must(t, err)
	link, err := f.pool.Attach(t.Context(), "session", size)
	must(t, err)
	t.Cleanup(func() { must(t, link.Close()) })
	done := make(chan relayResult, 1)
	go func() {
		reason, err := link.Relay(t.Context(), console, console.Resizes())
		done <- relayResult{reason, err}
	}()
	out := realTerminal{console: console, done: done}
	out.screen(t, "M09B-READY")
	return out
}

func (c realTerminal) send(t *testing.T, data string) {
	t.Helper()
	must(t, c.console.Send(t.Context(), []byte(data)))
}

func (c realTerminal) detach(t *testing.T) {
	t.Helper()
	c.send(t, "\x1a")
	select {
	case result := <-c.done:
		if result.err != nil || result.reason != attach.Suspended {
			t.Fatalf("detach: %+v", result)
		}
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
}

func (c realTerminal) screen(t *testing.T, fragment string) {
	t.Helper()
	const maxFrames = 1024
	for i := 0; i < maxFrames; i++ {
		frame := c.console.Snapshot()
		if frame.Frames > 0 && strings.Contains(strings.Join(frame.Lines, "\n"), fragment) {
			return
		}
		select {
		case <-c.console.Updates():
		case result := <-c.done:
			t.Fatalf("waiting for %q: %+v", fragment, result)
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
	t.Fatalf("frame limit waiting for %q", fragment)
}

func reply(text string) fakemodel.Reply {
	return fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text(text)}}
}

func writeFixture(t *testing.T, root, path, value string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(root, path), []byte(value), 0o600))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
