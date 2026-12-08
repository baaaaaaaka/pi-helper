package vtclient

import (
	"strconv"
	"strings"
)

type Modes struct {
	AlternateScreen, BracketedPaste, Focus, SynchronizedOutput bool
	CursorVisible, Wrap, ThemeUpdates, ModifyOtherKeys         bool
	MouseX10, MouseNormal, MouseButton, MouseAny, MouseSGR     bool
	KittyKeyboard                                              int
}

func DefaultModes() Modes { return Modes{CursorVisible: true, Wrap: true} }

func (t *Terminal) csi(value string) {
	if len(value) < 3 {
		return
	}
	body, final := value[2:len(value)-1], value[len(value)-1]
	switch {
	case strings.HasPrefix(body, "?"):
		t.private(body[1:], final)
	case strings.HasPrefix(body, ">"):
		t.extended(body[1:], final)
	case strings.HasPrefix(body, "<") && final == 'u':
		t.modes.KittyKeyboard = max(0, t.modes.KittyKeyboard-max(1, number(body[1:])))
	default:
		t.screen().csi(body, final)
	}
}

func number(s string) int {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return 0
	}
	return int(n)
}

func (s *screen) csi(body string, final byte) {
	left, right, _ := strings.Cut(body, ";")
	parameter := number(left)
	n := max(1, parameter)
	x, y := s.x, s.y
	switch final {
	case 'A':
		s.move(x, y-n)
	case 'B', 'e':
		s.move(x, y+n)
	case 'C', 'a':
		s.move(x+n, y)
	case 'D':
		s.move(x-n, y)
	case 'E':
		s.move(0, y+n)
	case 'F':
		s.move(0, y-n)
	case 'G', '`':
		s.move(n-1, y)
	case 'H', 'f':
		s.move(max(1, number(right))-1, n-1)
	case 'd':
		s.move(x, n-1)
	case 'J':
		s.eraseDisplay(parameter)
	case 'K':
		s.eraseLine(parameter)
	case 'S':
		s.scroll(n)
	case 's':
		s.savedX, s.savedY = x, y
	case 'u':
		s.move(s.savedX, s.savedY)
	}
}

func (t *Terminal) private(body string, final byte) {
	if final != 'h' && final != 'l' {
		return
	}
	for mode := range strings.SplitSeq(body, ";") {
		t.mode(mode, final)
	}
}

func (t *Terminal) mode(mode string, final byte) {
	on := final == 'h'
	switch mode {
	case "7":
		t.modes.Wrap = on
	case "9":
		t.modes.MouseX10 = on
	case "25":
		t.modes.CursorVisible = on
	case "1000":
		t.modes.MouseNormal = on
	case "1002":
		t.modes.MouseButton = on
	case "1003":
		t.modes.MouseAny = on
	case "1004":
		t.modes.Focus = on
	case "1006":
		t.modes.MouseSGR = on
	case "47", "1047", "1049":
		t.alternate(final)
	case "2004":
		t.modes.BracketedPaste = on
	case "2026":
		if t.modes.SynchronizedOutput && !on {
			t.frames++
		}
		t.modes.SynchronizedOutput = on
	case "2031":
		t.modes.ThemeUpdates = on
	}
}

func (t *Terminal) alternate(final byte) {
	switch {
	case final == 'h' && !t.modes.AlternateScreen:
		t.alt = newScreen(t.size)
		t.modes.AlternateScreen = true
	case final == 'l':
		t.modes.AlternateScreen = false
		t.alt = screen{}
	}
}

func (t *Terminal) extended(body string, final byte) {
	switch {
	case final == 'u':
		t.modes.KittyKeyboard = min(32, t.modes.KittyKeyboard+1)
	case final == 'm' && strings.HasPrefix(body, "4;"):
		t.modes.ModifyOtherKeys = body != "4;0"
	}
}

func queryReply(value string) string {
	switch value {
	case "\x1b[c", "\x1b[0c":
		return "\x1b[?1;2c"
	case "\x1b[?u":
		return "\x1b[?0u"
	case "\x1b[16t":
		return "\x1b[6;16;8t"
	case "\x1b]10;?\x07", "\x1b]10;?\x1b\\":
		return "\x1b]10;rgb:cccc/cccc/cccc\x1b\\"
	case "\x1b]11;?\x07", "\x1b]11;?\x1b\\":
		return "\x1b]11;rgb:0000/0000/0000\x1b\\"
	}
	body, ok := strings.CutPrefix(value, "\x1b]4;")
	if ok {
		key, tail, _ := strings.Cut(body, ";")
		if tail == "?\x07" || tail == "?\x1b\\" {
			return "\x1b]4;" + key + ";rgb:0000/0000/0000\x1b\\"
		}
	}
	return ""
}
