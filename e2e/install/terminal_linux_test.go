package installtest

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	maxTranscript = 1 << 20
	commandLimit  = 3 * time.Minute
)

type terminalRun struct {
	t      *testing.T
	in     io.WriteCloser
	chunks <-chan string
	done   <-chan error
	ctx    context.Context
	text   strings.Builder
	cursor int
}

func (e journey) terminal(t *testing.T, args ...string) *terminalRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), commandLimit)
	cmd := exec.CommandContext(ctx, filepath.Join(e.assets, "pty"), args...)
	cmd.Dir, cmd.Env = e.home, e.env
	in, err := cmd.StdinPipe()
	must(t, err)
	out, err := cmd.StdoutPipe()
	must(t, err)
	cmd.Stderr = cmd.Stdout
	must(t, cmd.Start())
	chunks := make(chan string)
	done := make(chan error, 1)
	go captureTerminal(ctx, cmd, out, chunks, done)
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return &terminalRun{t: t, in: in, chunks: chunks, done: done, ctx: ctx}
}

func captureTerminal(ctx context.Context, cmd *exec.Cmd, out io.Reader, chunks chan<- string, done chan<- error) {
	defer close(done)
	defer close(chunks)
	var buffer [4096]byte
	for consumed := 0; consumed < maxTranscript; {
		n, err := out.Read(buffer[:])
		consumed += n
		if n > 0 {
			select {
			case chunks <- string(buffer[:n]):
			case <-ctx.Done():
				done <- cmd.Wait()
				return
			}
		}
		if err != nil {
			done <- cmd.Wait()
			return
		}
	}
	_ = cmd.Process.Kill()
	done <- fmt.Errorf("terminal transcript exceeded %d bytes: %v", maxTranscript, cmd.Wait())
}

func (r *terminalRun) expect(text, reply string) {
	r.t.Helper()
	for range maxTranscript {
		if pos := strings.Index(r.text.String()[r.cursor:], text); pos >= 0 {
			r.cursor += pos + len(text)
			if reply != "" {
				_, err := io.WriteString(r.in, reply)
				must(r.t, err)
			}
			return
		}
		if !r.read() {
			break
		}
	}
	r.t.Fatalf("expected %q (terminal exit %v)\n%s", text, <-r.done, r.text.String())
}

func (r *terminalRun) read() bool {
	select {
	case chunk, ok := <-r.chunks:
		r.text.WriteString(chunk)
		return ok
	case <-r.ctx.Done():
		return false
	}
}

func (r *terminalRun) finish() string {
	r.t.Helper()
	for range maxTranscript {
		if !r.read() {
			if err := <-r.done; err != nil {
				r.t.Fatalf("terminal failed: %v\n%s", err, r.text.String())
			}
			must(r.t, r.ctx.Err())
			return r.text.String()
		}
	}
	r.t.Fatal("terminal transcript exceeded read limit")
	return ""
}
