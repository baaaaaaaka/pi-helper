package setup

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

type exchange struct{ expect, send string }

var candidate = Model{Provider: "test", ID: "chat", Levels: []string{"off", "high"}, Recommended: true, Preferred: "high"}

func TestFirstRunTerminal(t *testing.T) {
	for _, c := range []struct {
		name  string
		auth  string
		setup []exchange
		err   error
		saved bool
	}{
		{"credentials", "ready", []exchange{{"Choose a default model [1]: ", "1"}, {"Choose a reasoning effort [high]: ", ""}}, nil, true},
		{"configured", "configured", nil, nil, false},
		{"login", "", []exchange{{"Choose how to configure Pi credentials [1]: ", "1"}, {"Choose a provider [1]: ", "1"}, {"Choose a default model [1]: ", "0"}}, nil, false},
		{"provider package", "", []exchange{{"Choose how to configure Pi credentials [1]: ", "2"}, {"Provider package address: ", "https://example.test/package.json"}, {"Choose a default model [1]: ", ""}, {"Choose a reasoning effort [high]: ", "off"}}, nil, true},
		{"provider declined", "", packageSteps(), ErrDeclined, false},
		{"provider timed out", "", stopPackageSteps(), context.DeadlineExceeded, false},
		{"provider import failed", "", stopPackageSteps(), errImport, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			runTerminalCase(t, c.auth, c.setup, c.err, c.saved)
		})
	}
}

var errImport = errors.New("credential import failed")

func packageSteps() []exchange {
	return []exchange{{"Choose how to configure Pi credentials [1]: ", "2"}, {"Provider package address: ", "https://example.test/package.json"}}
}

func stopPackageSteps() []exchange {
	return append(packageSteps(), exchange{"Provider package address: ", ""}, exchange{"Retry this step? (y/n) [y]: ", "n"})
}

func runTerminalCase(t *testing.T, auth string, steps []exchange, wantErr error, saved bool) {
	master, slave := openPTY(t)
	var trace []string
	var stored string
	deps := Flow{
		SelectProxy: func(context.Context) error {
			trace = append(trace, "proxy")
			_, err := (Terminal{In: slave, Out: slave}).Ask("Use SSH proxy for Pi? (y/n)", "n")
			return err
		},
		Inspect: func(context.Context) (Inventory, error) {
			if len(trace) == 0 {
				return Inventory{}, errors.New("inspected before proxy selection")
			}
			inv := Inventory{Providers: []LoginProvider{{ID: "test", Name: "Test"}}}
			if auth != "" {
				inv.Models = []Model{candidate}
			}
			inv.DefaultModel = auth == "configured"
			return inv, nil
		},
		Login:       func(_ context.Context, p LoginProvider) error { auth = p.ID; return nil },
		AddProvider: func(_ context.Context, _ string) error { auth = "ready"; return wantErr },
		SaveDefault: func(_ context.Context, _ Model, level string) error { stored = level; return nil },
	}
	finished := make(chan error, 1)
	go func() {
		finished <- errors.Join(deps.Run(t.Context(), Terminal{In: slave, Out: slave}), slave.Close())
	}()
	steps = append([]exchange{{"Use SSH proxy for Pi? (y/n) [n]: ", "n"}}, steps...)
	transcript := drive(t, master, steps)
	if err := <-finished; !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if (stored != "") != saved {
		t.Fatalf("saved level = %q", stored)
	}
	if strings.Contains(transcript, "Apply recommended configuration") {
		t.Fatal(transcript)
	}
	if strings.Contains(transcript, "Pi credentials") && auth == "configured" {
		t.Fatal(transcript)
	}
}

func drive(t *testing.T, master *os.File, steps []exchange) string {
	t.Helper()
	r := bufio.NewReader(master)
	var out strings.Builder
	for _, step := range steps {
		for range maxPromptTranscript {
			b, err := r.ReadByte()
			if err != nil {
				t.Fatalf("waiting for %q: %v\n%s", step.expect, err, out.String())
			}
			out.WriteByte(b)
			if strings.HasSuffix(out.String(), step.expect) {
				break
			}
		}
		if !strings.HasSuffix(out.String(), step.expect) {
			t.Fatalf("missing %q", step.expect)
		}
		if _, err := io.WriteString(master, step.send+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	tail, err := io.ReadAll(io.LimitReader(r, maxPromptTranscript))
	if err != nil && !errors.Is(err, unix.EIO) {
		t.Fatal(err)
	}
	return out.String() + string(tail)
}

const maxPromptTranscript = 1 << 16

func openPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	return master, slave
}
