package terminal

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const (
	eventDeadline = 15 * time.Second
	idleBudget    = 2 * time.Second
	busyBudget    = 300 * time.Millisecond
)

type color string

const (
	trueColor  color = "truecolor"
	indexed    color = "256color"
	monochrome color = "no-color"
)

type profile struct {
	term  string
	color color
}

func (p profile) env() []string {
	out := []string{"TERM=" + p.term}
	switch p.color {
	case trueColor:
		out = append(out, "COLORTERM=truecolor", "PI_TRUE_COLOR=1")
	case monochrome:
		out = append(out, "NO_COLOR=1")
	}
	return out
}

type fixture struct {
	binary, root, runtime, session string
	env                            []string
	model                          *fakemodel.Server
}

func setup(t *testing.T, p profile) *fixture {
	t.Helper()
	if os.Getenv("PIH_TERMINAL_CONTAINER") != "1" {
		t.Skip("run real terminal tests with bash e2e/terminal/run.sh <scratch>")
	}
	for _, name := range [...]string{"PIH_TERMINAL_BINARY", "PIH_PI_ENTRY", "PIH_HOST_ENTRY"} {
		if _, err := os.Stat(os.Getenv(name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// Unix-domain sockets have a smaller path limit than a Go test name.
	root, err := os.MkdirTemp("", "r8-")
	must(t, err)
	t.Cleanup(func() { must(t, os.RemoveAll(root)) })
	model := fakemodel.New()
	t.Cleanup(model.Close)
	f := &fixture{binary: os.Getenv("PIH_TERMINAL_BINARY"), root: root, model: model,
		runtime: filepath.Join(root, "run", "pih"), session: filepath.Join(root, "pi", "sessions", "r8.jsonl")}
	f.env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "LANG=C.UTF-8",
		"XDG_RUNTIME_DIR=" + filepath.Dir(f.runtime), "PI_CODING_AGENT_DIR=" + filepath.Join(root, "pi"),
		"PIH_PI_ENTRY=" + os.Getenv("PIH_PI_ENTRY"), "PIH_HOST_ENTRY=" + os.Getenv("PIH_HOST_ENTRY"),
		"PI_OFFLINE=1", "TMPDIR=" + root}, p.env()...)
	f.seed(t)
	f.start(t)
	return f
}

func (f *fixture) seed(t *testing.T) {
	t.Helper()
	models := fmt.Sprintf(`{"providers":{"fixture":{"baseUrl":%q,"api":"openai-completions","apiKey":"fixture","models":[{"id":"r8","name":"R8 Model"}]}}}`, f.model.URL())
	settings := `{"defaultProvider":"fixture","defaultModel":"r8","retry":{"enabled":false},"theme":"dark","quietStartup":true,"tuiMode":"regular"}`
	header := fmt.Sprintf(`{"type":"session","version":3,"id":"585e674f-2956-4363-a23d-3cd408c28d5a","timestamp":"2025-01-01T00:00:00.000Z","cwd":%q}`, f.root)
	seeds := map[string]string{
		"pi/settings.json": settings, "pi/models.json": models,
		"pi/sessions/r8.jsonl": header + "\n", ".pi/extensions/r8.ts": extension,
	}
	for name, content := range seeds {
		path := filepath.Join(f.root, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, []byte(content), 0600))
	}
}

const extension = `
import { existsSync, writeFileSync } from "node:fs";

export default function (pi) {
    pi.on("agent_end", () => {
        if (existsSync("run-end")) writeFileSync("run-end", "R8-DONE");
    });
    pi.on("session_start", (_event, ctx) => {
        ctx.ui.setFooter((_tui, theme) => ({
            render(width) { return [theme.fg("accent", "R8:" + width + " 中文🙂!")]; },
            invalidate() {},
        }));
    });
}
`

func (f *fixture) start(t *testing.T) {
	t.Helper()
	ready := make(chan struct{}, 1)
	sut := harness.NewProcessSUT(harness.SUTConfig{}, harness.ProcessSpec{
		Name: "pih", Binary: f.binary, Args: []string{"daemon", "run"}, Dir: f.root,
		Env: func(string) []string { return f.env },
		ObserveLine: func(line string) {
			if line == "pih daemon ready" {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		},
	})
	ctx := timeout(t)
	must(t, sut.Start(ctx))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), eventDeadline)
		defer cancel()
		if err := sut.Stop(ctx); err != nil || t.Failed() {
			t.Logf("daemon log (stop: %v)\n%s", err, sut.Output())
			must(t, err)
		}
	})
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatalf("daemon ready: %v\n%s", ctx.Err(), sut.Output())
	}
}

func (f *fixture) command(ctx context.Context, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env, cmd.Dir = f.env, f.root
	return cmd
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func timeout(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), eventDeadline)
	t.Cleanup(cancel)
	return ctx
}

func next[T any](t *testing.T, ctx context.Context, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		var zero T
		return zero
	}
}

type result struct {
	reason attach.Reason
	err    error
}

func (r result) check(t *testing.T, want attach.Reason) {
	t.Helper()
	valid := r.err == nil
	switch want {
	case "":
		valid = errors.Is(r.err, net.ErrClosed)
	case attach.Slow:
		valid = errors.Is(r.err, attach.ErrSlow)
	}
	if r.reason != want || !valid {
		t.Fatalf("relay closed with %q, %v; want %q", r.reason, r.err, want)
	}
}
