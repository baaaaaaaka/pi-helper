package attach

import (
	"strings"
	"testing"
)

func TestMonochromePreservesTerminalControls(t *testing.T) {
	var s sgrFilter
	first := s.write([]byte("\x1b[?1049h\x1b[38;"))
	second := s.write([]byte("2;0;255;0m中\x1b[>4;2m\x1b[0m\x1b[?2026l"))
	if got := string(first) + string(second); got != "\x1b[?1049h中\x1b[>4;2m\x1b[?2026l" {
		t.Fatalf("monochrome output: %q", got)
	}
}

func TestConfiguredEscapeTimeout(t *testing.T) {
	for _, value := range [...]string{"", "NaN", "-1", "+Inf", "10001"} {
		if got := escapeTimeout(value); got != escapeDelay {
			t.Errorf("escape timeout %q = %s", value, got)
		}
	}
	if got := escapeTimeout("850.5").Microseconds(); got != 850500 {
		t.Errorf("configured timeout = %d µs", got)
	}
}

func BenchmarkMonochrome(b *testing.B) {
	line := "\x1b[38;2;20;40;60m" + strings.Repeat("example text ", 20) + "\x1b[0m\r\n"
	frame := []byte(strings.Repeat(line, 100))
	b.SetBytes(int64(len(frame)))
	var filter sgrFilter
	for b.Loop() {
		filter.write(frame)
	}
}
