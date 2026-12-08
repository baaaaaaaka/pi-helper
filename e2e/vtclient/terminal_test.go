package vtclient_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/vtclient"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

func TestFragmentedFrameAndModes(t *testing.T) {
	term, err := vtclient.New(attach.Size{Columns: 20, Rows: 5})
	if err != nil {
		t.Fatal(err)
	}
	const seq = "shell\x1b[?1049h\x1b[?2004;1004h\x1b[>1u\x1b[?2026h\x1b[?25l\x1b[2;3H中👩‍💻!\x1b[?2026l"
	for _, b := range []byte(seq) {
		if err := term.Write(context.Background(), []byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	frame := term.Snapshot()
	if frame.Lines[1] != "  中👩‍💻!" || frame.Column != 7 || frame.Frames != 1 {
		t.Fatalf("incorrect screen: %+v", frame)
	}
	if !frame.Modes.AlternateScreen || !frame.Modes.BracketedPaste || !frame.Modes.Focus || frame.Modes.CursorVisible || frame.Modes.KittyKeyboard != 1 {
		t.Fatalf("incorrect modes: %+v", frame.Modes)
	}
	write(t, term, "\x1b[<u\x1b[?2004;1004l\x1b[?25h\x1b[?1049l")
	frame = term.Snapshot()
	if frame.Lines[0] != "shell" || frame.Modes != vtclient.DefaultModes() {
		t.Fatalf("incorrect reset: %+v", frame)
	}
}

func TestResizeAndClear(t *testing.T) {
	term, err := vtclient.New(attach.Size{Columns: 300, Rows: 100})
	if err != nil {
		t.Fatal(err)
	}
	write(t, term, "\x1b[100;300H!\x1b[1;19H中")
	if err := term.Resize(attach.Size{Columns: 20, Rows: 5}); err != nil {
		t.Fatal(err)
	}
	s := term.Snapshot()
	if len(s.Lines) != 5 || !strings.HasSuffix(s.Lines[0], "中") || s.Column != 19 {
		t.Fatalf("resize: %+v", s)
	}
	write(t, term, "\x1b[1;20H\x1b[K")
	if line := term.Snapshot().Lines[0]; line != "" {
		t.Fatalf("erased half of wide cell: %q", line)
	}
}

func write(t *testing.T, term *vtclient.Terminal, s string) {
	t.Helper()
	if err := term.Write(context.Background(), []byte(s)); err != nil {
		t.Fatal(err)
	}
}
