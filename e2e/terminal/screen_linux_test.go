package terminal

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/local/ansi"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const (
	shellLine   = "original shell"
	enterAlt    = "\x1b[?1049h"
	leaveAlt    = "\x1b[?1049l"
	detachReset = "\x1b[?2004l\x1b[?7h\x1b[?25h" + leaveAlt
	maxUpdates  = 4096
)

const maxTerminalOutput = 4 << 20

type frame struct {
	screen vtclient.Snapshot
	at     time.Time
	color  color
}

type monitor struct {
	*vtclient.Terminal
	first         chan frame
	output        []byte
	frameStart    int
	framesAtReset uint64
	drawing       bool
}

func newMonitor(t *testing.T, size attach.Size) *monitor {
	t.Helper()
	vt, err := vtclient.New(size)
	must(t, err)
	must(t, vt.Write(t.Context(), []byte(shellLine)))
	return &monitor{Terminal: vt, first: make(chan frame, 1)}
}

func (m *monitor) Write(ctx context.Context, p []byte) error {
	if len(m.output)+len(p) > maxTerminalOutput {
		return fmt.Errorf("terminal output exceeds %d bytes", maxTerminalOutput)
	}
	m.output = append(m.output, p...)
	if err := m.Terminal.Write(ctx, p); err != nil {
		return err
	}
	snapshot := m.Snapshot()
	if !snapshot.Modes.AlternateScreen {
		m.drawing = false
		m.frameStart = len(m.output)
		m.framesAtReset = snapshot.Frames
	} else if !m.drawing && snapshot.Frames > m.framesAtReset {
		m.drawing = true
		select {
		case m.first <- frame{snapshot, time.Now(), colorOf(m.output[m.frameStart:])}:
		default:
			return fmt.Errorf("terminal produced too many first frames")
		}
	}
	return nil
}

func colorOf(p []byte) color {
	switch {
	case bytes.Contains(p, []byte("\x1b[38;2;")):
		return trueColor
	case bytes.Contains(p, []byte("\x1b[38;5;")):
		return indexed
	default:
		return monochrome
	}
}

func assertColor(t *testing.T, f frame, want color) {
	t.Helper()
	if f.color != want {
		t.Errorf("first frame color = %s, want %s", f.color, want)
	}
}

func (m *monitor) fullscreen(t *testing.T, attachments int) {
	t.Helper()
	entered, exited := 0, 0
	active := false
	for offset := 0; offset < len(m.output); {
		_, n := ansi.Scan(m.output[offset:])
		if n == 0 {
			break
		}
		end := offset + n
		switch string(m.output[offset:end]) {
		case enterAlt:
			// Pi reissues this command when it restarts its renderer on the same screen.
			if !active {
				entered++
				active = true
			}
		case leaveAlt:
			if !bytes.HasSuffix(m.output[:end], []byte(detachReset)) {
				t.Fatal("alternate screen exit without a terminal reset")
			}
			if active {
				exited++
				active = false
			}
		}
		offset = end
	}
	if entered != attachments || exited != attachments {
		t.Fatalf("fullscreen entries=%d exits=%d, want %d of each", entered, exited, attachments)
	}
}

func (m *monitor) restored(t *testing.T) {
	t.Helper()
	m.fullscreen(t, 1)
	s := m.Snapshot()
	if s.Modes != vtclient.DefaultModes() || s.Lines[0] != shellLine {
		t.Fatalf("terminal did not restore: modes=%+v shell=%q", s.Modes, s.Lines[0])
	}
}

type client struct {
	*monitor
	link   attach.Link
	result chan result
}

func (f *fixture) attach(t *testing.T, screen *monitor, console attach.Console) (*client, time.Time) {
	t.Helper()
	size, err := screen.Size()
	must(t, err)
	start := time.Now()
	link, err := app.OpenTerminal(timeout(t), f.runtime, f.session, size)
	must(t, err)
	c := &client{screen, link, make(chan result, 1)}
	t.Cleanup(func() { must(t, link.Close()) })
	go func() {
		reason, err := link.Relay(t.Context(), console, screen.Resizes())
		c.result <- result{reason, err}
	}()
	return c, start
}

func (f *fixture) connect(t *testing.T, size attach.Size) (*client, time.Time) {
	t.Helper()
	m := newMonitor(t, size)
	return f.attach(t, m, m)
}

func (c *client) firstFrame(t *testing.T, start time.Time, budget time.Duration) frame {
	t.Helper()
	return c.monitor.firstFrame(t, start, budget, c.result)
}

func (m *monitor) firstFrame(t *testing.T, start time.Time, budget time.Duration, ended <-chan result) frame {
	t.Helper()
	ctx := timeout(t)
	select {
	case got := <-m.first:
		checkLatency(t, start, got, budget)
		assertFrame(t, got.screen)
		// The fallback can arrive after the first paint. Keep that paint's contents and cursor.
		keyboard := m.waitFor(t, "modifyOtherKeys", ended, func(s vtclient.Snapshot) bool {
			return s.Modes.ModifyOtherKeys
		})
		got.screen.Modes.ModifyOtherKeys = keyboard.Modes.ModifyOtherKeys
		return got
	case closed := <-ended:
		t.Fatalf("relay closed before first frame: %+v", closed)
	case <-ctx.Done():
		t.Fatalf("first frame: %v, screen: %q", ctx.Err(), m.Snapshot().Lines)
	}
	return frame{}
}

func checkLatency(t *testing.T, start time.Time, got frame, budget time.Duration) {
	t.Helper()
	if budget == 0 {
		return
	}
	elapsed := got.at.Sub(start)
	t.Logf("full first frame in %s (budget %s)", elapsed, budget)
	if elapsed > budget {
		t.Errorf("attach latency %s exceeds %s", elapsed, budget)
	}
}

func assertFrame(t *testing.T, s vtclient.Snapshot) {
	t.Helper()
	footer := fmt.Sprintf("R8:%d 中文🙂!", s.Size.Columns)
	if len(s.Lines) != s.Size.Rows || s.Lines[len(s.Lines)-1] != footer {
		t.Fatalf("missing footer %q in %dx%d first frame: %q", footer, s.Size.Columns, s.Size.Rows, s.Lines)
	}
	if !s.Modes.AlternateScreen || !s.Modes.BracketedPaste || !s.Modes.Focus ||
		s.Modes.SynchronizedOutput || s.Modes.Wrap {
		t.Fatalf("incomplete fullscreen frame: %+v", s.Modes)
	}
}

func assertInitialFrame(t *testing.T, s vtclient.Snapshot) {
	t.Helper()
	assertFrame(t, s)
	want := make([]string, s.Size.Rows)
	bar := strings.Repeat("─", s.Size.Columns)
	editor := len(want) - 4
	want[editor], want[editor+2], want[editor+3] = bar, bar, fmt.Sprintf("R8:%d 中文🙂!", s.Size.Columns)
	// Pi shows these notices when optional search tools are absent in the image.
	got := slices.Clone(s.Lines)
	if s.Size.Columns == 20 && got[0] == " skipping download." {
		got[0] = ""
	}
	if s.Size.Columns >= 80 && editor > 3 {
		omitToolNotice(got, "fd", []int{1})
		omitToolNotice(got, "ripgrep", []int{1, 2})
	}
	if !slices.Equal(want, got) {
		t.Fatalf("cold screen\nwant %q\n got %q", want, s.Lines)
	}
}

func omitToolNotice(lines []string, tool string, rows []int) {
	notice := fmt.Sprintf(" Warning: %s not found. Offline mode enabled, skipping download.", tool)
	for _, row := range rows {
		if lines[row] == notice {
			lines[row] = ""
		}
	}
}

type screenBuffer string

const (
	fullscreen screenBuffer = "fullscreen"
	primary    screenBuffer = "primary"
)

func (m *monitor) await(t *testing.T, target screenBuffer, want string, ended <-chan result) vtclient.Snapshot {
	t.Helper()
	s := m.waitFor(t, fmt.Sprintf("%q on %s", want, target), ended, func(s vtclient.Snapshot) bool {
		return s.Modes.AlternateScreen == (target == fullscreen) && strings.Contains(strings.Join(s.Lines, "\n"), want)
	})
	if target == fullscreen {
		assertFrame(t, s)
	} else if s.Modes != vtclient.DefaultModes() {
		t.Fatalf("terminal reset: %+v", s.Modes)
	}
	return s
}

func (m *monitor) waitFor(t *testing.T, label string, ended <-chan result, match func(vtclient.Snapshot) bool) vtclient.Snapshot {
	t.Helper()
	ctx := timeout(t)
	for i := 0; i < maxUpdates; i++ {
		s := m.Snapshot()
		if match(s) {
			return s
		}
		select {
		case <-m.Updates():
		case closed := <-ended:
			t.Fatalf("waiting for %s: %+v", label, closed)
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v (screen %q, modes %+v)", label, ctx.Err(), s.Lines, s.Modes)
		}
	}
	t.Fatalf("too many updates waiting for %s", label)
	return vtclient.Snapshot{}
}

func (c *client) await(t *testing.T, want string) vtclient.Snapshot {
	t.Helper()
	return c.monitor.await(t, fullscreen, want, c.result)
}

func (c *client) send(t *testing.T, input string) {
	t.Helper()
	must(t, c.Send(timeout(t), []byte(input)))
}

func (c *client) closed(t *testing.T, reason attach.Reason) {
	t.Helper()
	next(t, timeout(t), c.result).check(t, reason)
	c.restored(t)
}

func (c *client) disconnect(t *testing.T) {
	t.Helper()
	must(t, c.link.Close())
	c.closed(t, "")
}

func sameScreen(t *testing.T, want, got vtclient.Snapshot) {
	t.Helper()
	if !slices.Equal(want.Lines, got.Lines) || want.Row != got.Row || want.Column != got.Column || want.Modes != got.Modes {
		t.Fatalf("reconnect changed screen\nwant (%d,%d) %+v %q\n got (%d,%d) %+v %q",
			want.Row, want.Column, want.Modes, want.Lines, got.Row, got.Column, got.Modes, got.Lines)
	}
}

func TestSplitFirstFrame(t *testing.T) {
	m := newMonitor(t, attach.Size{Columns: 30, Rows: 5})
	tail, err := writeFrames(t.Context(), m, []byte(enterAlt+"\x1b[?2026hcomplete\x1b[?20"))
	must(t, err)
	select {
	case <-m.first:
		t.Fatal("published a frame before the synchronized output ended")
	default:
	}
	_, err = writeFrames(t.Context(), m, append(tail, "26l"...))
	must(t, err)
	if got := next(t, timeout(t), m.first).screen.Lines[0]; got != "complete" {
		t.Fatalf("first published row = %q", got)
	}
}
