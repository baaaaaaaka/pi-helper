package terminal

import (
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

func TestTerminalProfiles(t *testing.T) {
	size := attach.Size{Columns: 80, Rows: 24}
	for _, term := range [...]string{"xterm-256color", "tmux-256color", "screen", "dumb"} {
		for _, colors := range [...]color{trueColor, indexed, monochrome} {
			t.Run(term+"/"+string(colors), func(t *testing.T) {
				t.Setenv("NO_COLOR", "")
				if colors == monochrome {
					t.Setenv("NO_COLOR", "1")
				}
				f := setup(t, profile{term, colors})
				c, start := f.connect(t, size)
				first := c.firstFrame(t, start, idleBudget)
				assertInitialFrame(t, first.screen)
				assertColor(t, first, colors)
				c.disconnect(t)
				c, start = f.connect(t, size)
				next := c.firstFrame(t, start, 0)
				sameScreen(t, first.screen, next.screen)
				assertColor(t, next, colors)
				c.disconnect(t)
			})
		}
	}
}

func TestResizeAndUnicode(t *testing.T) {
	f := setup(t, profile{"xterm-256color", trueColor})
	c, start := f.connect(t, attach.Size{Columns: 20, Rows: 5})
	initial := c.firstFrame(t, start, idleBudget)
	assertInitialFrame(t, initial.screen)
	c.send(t, "A中文🙂Z\x1b[D!")
	narrow := c.await(t, "A中文🙂!Z")
	// The cursor is on Z, after 1+2+2+2+1 display cells.
	if narrow.Column != 8 {
		t.Errorf("Unicode editor cursor = %d, want 8", narrow.Column)
	}
	large := attach.Size{Columns: 300, Rows: 100}
	must(t, c.Resize(large))
	wide := c.await(t, "R8:300 中文🙂!")
	c.disconnect(t)
	c, start = f.connect(t, large)
	sameScreen(t, wide, c.firstFrame(t, start, 0).screen)
	c.disconnect(t)
}

func TestOneMiBPaste(t *testing.T) {
	f := setup(t, profile{"xterm-256color", indexed})
	size := attach.Size{Columns: 80, Rows: 24}
	c, start := f.connect(t, size)
	assertInitialFrame(t, c.firstFrame(t, start, idleBudget).screen)
	const pasteBytes = 1 << 20
	const first, last = "r8-paste-start-", "-r8-paste-end"
	payload := first + strings.Repeat("x", pasteBytes-len(first)-len(last)) + last
	c.send(t, "\x1b[200~"+payload+"\x1b[201~")
	draft := c.await(t, "paste")
	c.disconnect(t)
	c, start = f.connect(t, size)
	sameScreen(t, draft, c.firstFrame(t, start, 0).screen)
	must(t, f.model.Enqueue(fakemodel.Reply{Steps: []fakemodel.Step{fakemodel.Text("paste delivered")}}))
	c.send(t, "\r")
	req, ok := f.model.WaitRequest(timeout(t), 1)
	if !ok || !strings.Contains(req.Body, payload) {
		t.Fatalf("model did not receive complete paste (%d request bytes)", len(req.Body))
	}
	c.await(t, "paste delivered")
	c.disconnect(t)
}

func TestBusyTakeoverAndReconnect(t *testing.T) {
	f := setup(t, profile{"xterm-256color", indexed})
	size := attach.Size{Columns: 80, Rows: 24}
	old, start := f.connect(t, size)
	assertInitialFrame(t, old.firstFrame(t, start, idleBudget).screen)
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	beginRun(t, f, old, gate)
	t.Setenv("NO_COLOR", "1")
	current, start := f.connect(t, size)
	takeover := current.firstFrame(t, start, busyBudget)
	assertColor(t, takeover, monochrome)
	assertText(t, takeover.screen.Lines, "still running")
	old.send(t, "stale client input")
	old.closed(t, attach.Replaced)
	current.send(t, "new client owns input")
	if screen := current.await(t, "new client owns input"); strings.Contains(strings.Join(screen.Lines, "\n"), "stale client input") {
		t.Fatal("replaced client could still enter input")
	}
	current.disconnect(t)
	t.Setenv("NO_COLOR", "")
	current, start = f.connect(t, size)
	reconnected := current.firstFrame(t, start, busyBudget)
	assertColor(t, reconnected, indexed)
	assertText(t, reconnected.screen.Lines, "still running")
	assertText(t, reconnected.screen.Lines, "new client owns input")
	gate.Release()
	current.await(t, "completed offline")
	if got := len(f.model.RequestTimes()); got != 1 {
		t.Errorf("model calls=%d, want 1", got)
	}
	current.disconnect(t)
}

func beginRun(t *testing.T, f *fixture, c *client, gate *fakemodel.Barrier) {
	t.Helper()
	must(t, f.model.Enqueue(fakemodel.Reply{Steps: []fakemodel.Step{
		fakemodel.Text("still running"), gate, fakemodel.Text(" then completed offline"),
	}}))
	c.send(t, "run an offline model turn\r")
	if !gate.Wait(timeout(t)) {
		t.Fatal("model did not reach streaming barrier")
	}
	c.await(t, "still running")
}

func assertText(t *testing.T, lines []string, want string) {
	t.Helper()
	if !strings.Contains(strings.Join(lines, "\n"), want) {
		t.Fatalf("expected %q in %q", want, lines)
	}
}

func TestFullscreenCannotBeChanged(t *testing.T) {
	f := setup(t, profile{"xterm-256color", indexed})
	size := attach.Size{Columns: 100, Rows: 32}
	c, start := f.connect(t, size)
	assertInitialFrame(t, c.firstFrame(t, start, idleBudget).screen)
	c.send(t, "/settings\r")
	c.await(t, "Type to search")
	c.send(t, "TUI mode")
	c.await(t, "normal scrollback")
	c.send(t, "\r")
	c.await(t, "Close active overlays before changing TUI mode")
	c.send(t, "\x03fullscreen draft")
	before := c.await(t, "fullscreen draft")
	c.disconnect(t)
	c, start = f.connect(t, size)
	sameScreen(t, before, c.firstFrame(t, start, 0).screen)
	c.disconnect(t)
}
