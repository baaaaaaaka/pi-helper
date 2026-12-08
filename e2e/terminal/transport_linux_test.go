package terminal

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"golang.org/x/sys/unix"
)

type delayedESC struct {
	*monitor
	fragmented bool
}

func (c *delayedESC) Read(ctx context.Context, p []byte) (int, error) {
	if c.fragmented {
		c.fragmented = false
		// An SSH packet carrying the rest of the key arrives after 400 ms.
		// Comparing the deadline models transport delay without a timed sleep.
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < 400*time.Millisecond {
			return 0, context.DeadlineExceeded
		}
		return copy(p, "[D"), nil
	}
	n, err := c.monitor.Read(ctx, p)
	if n == 1 && p[0] == '\x1b' {
		c.fragmented = true
	}
	return n, err
}

func TestSSHEscapeFragment(t *testing.T) {
	t.Setenv("PI_TUI_ESC_TIMEOUT", "2000")
	f := setup(t, profile{"xterm-256color", indexed})
	size := attach.Size{Columns: 80, Rows: 24}
	m := newMonitor(t, size)
	c, start := f.attach(t, m, &delayedESC{monitor: m})
	assertInitialFrame(t, c.firstFrame(t, start, idleBudget).screen)
	c.send(t, "AZ")
	c.await(t, "AZ")
	c.send(t, "\x1b")
	c.send(t, "!")
	edited := c.await(t, "A!Z")
	c.disconnect(t)
	c, start = f.connect(t, size)
	sameScreen(t, edited, c.firstFrame(t, start, 0).screen)
	c.disconnect(t)
}

const bytesPerSecond = 10_000

type rateLimited struct {
	*monitor
	enabled atomic.Bool
	backlog chan struct{}
}

func (c *rateLimited) Write(ctx context.Context, p []byte) error {
	if !c.enabled.Load() {
		return c.monitor.Write(ctx, p)
	}
	duration := time.Duration(len(p)) * time.Second / bytesPerSecond
	if duration > time.Second {
		select {
		case c.backlog <- struct{}{}:
		default:
		}
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return c.monitor.Write(ctx, p)
	}
}

func TestSlowClientDoesNotBlockHost(t *testing.T) {
	f := setup(t, profile{"xterm-256color", indexed})
	size := attach.Size{Columns: 300, Rows: 100}
	terminal := newMonitor(t, size)
	slow := &rateLimited{monitor: terminal, backlog: make(chan struct{}, 1)}
	c, start := f.attach(t, terminal, slow)
	c.firstFrame(t, start, idleBudget)
	agentDone := signalPipe(t, filepath.Join(f.root, "run-end"))
	gate := fakemodel.NewBarrier()
	defer gate.Release()
	const floodLine = "a visible line with enough data to fill the viewport "
	flood := strings.Repeat(strings.Repeat(floodLine, 5)+"\n", 95)
	must(t, f.model.Enqueue(fakemodel.Reply{Steps: []fakemodel.Step{
		fakemodel.Text(flood), gate, fakemodel.Text("\nend reached with slow client"),
	}}))
	slow.enabled.Store(true)
	c.send(t, "generate a large frame\r")
	next(t, timeout(t), slow.backlog)
	gate.Release()
	if got := next(t, timeout(t), agentDone); got != "R8-DONE" {
		t.Fatalf("agent end: %q", got)
	}
	select {
	case closed := <-c.result:
		t.Fatalf("client closed before agent finished: %+v", closed)
	default:
	}
	c.closed(t, attach.Slow)
	fast, start := f.connect(t, size)
	assertText(t, fast.firstFrame(t, start, 0).screen.Lines, "end reached with slow client")
	fast.disconnect(t)
}

func signalPipe(t *testing.T, path string) <-chan string {
	t.Helper()
	must(t, unix.Mkfifo(path, 0600))
	pipe, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK, 0600)
	must(t, err)
	t.Cleanup(func() { closeStream(t, pipe) })
	done := make(chan string, 1)
	go func() {
		var data [len("R8-DONE")]byte
		if _, err := io.ReadFull(pipe, data[:]); err != nil {
			done <- fmt.Sprint(err)
			return
		}
		done <- string(data[:])
	}()
	return done
}
