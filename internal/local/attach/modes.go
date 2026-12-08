package attach

import (
	"strconv"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/local/ansi"
)

const maxKeyboardDepth = 32

type keyboardModes struct {
	tail       []byte
	kitty      int
	modifyKeys bool
}

func (m *keyboardModes) observe(chunk []byte) {
	data := append(m.tail, chunk...)
	offset := 0
	for offset < len(data) {
		kind, n := ansi.Scan(data[offset:])
		if n == 0 {
			break
		}
		if kind == ansi.CSI {
			m.csi(string(data[offset : offset+n]))
		}
		offset += n
	}
	m.tail = append(m.tail[:0], data[offset:]...)
}

func (m *keyboardModes) csi(sequence string) {
	switch {
	case strings.HasPrefix(sequence, "\x1b[>") && strings.HasSuffix(sequence, "u"):
		m.kitty = min(maxKeyboardDepth, m.kitty+1)
	case strings.HasPrefix(sequence, "\x1b[<") && strings.HasSuffix(sequence, "u"):
		n, _ := strconv.ParseUint(sequence[3:len(sequence)-1], 10, 8)
		m.kitty = max(0, m.kitty-max(1, int(n)))
	case strings.HasPrefix(sequence, "\x1b[>4;") && strings.HasSuffix(sequence, "m"):
		m.modifyKeys = sequence != "\x1b[>4;0m"
	}
}

func (r *renderer) reset() []byte {
	keys := strings.Repeat("\x1b[<u", r.modes.kitty)
	if r.modes.modifyKeys {
		keys += "\x1b[>4;0m"
	}
	// CAN ensures an interrupted OSC or CSI cannot consume the reset commands.
	return []byte("\x18" + keys + reset)
}
