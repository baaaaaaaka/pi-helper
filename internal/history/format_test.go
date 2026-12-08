package history

import (
	"strings"
	"testing"
)

func TestTruncateRunes(t *testing.T) {
	tests := []struct {
		name     string
		s        string
		maxRunes int
		want     string
	}{
		{"zero limit", "hello", 0, ""},
		{"negative limit", "hello", -1, ""},
		{"under limit", "hi", 10, "hi"},
		{"exact limit", "hello", 5, "hello"},
		{"over limit", "hello world", 5, "hello…"},
		{"multibyte under", "你好世界", 10, "你好世界"},
		{"multibyte over", "你好世界测试", 4, "你好世界…"},
		{"empty string", "", 5, ""},
		{"single char over", "ab", 1, "a…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := truncateRunes(tt.s, tt.maxRunes); got != tt.want {
				t.Errorf("truncateRunes(%q, %d) = %q, want %q", tt.s, tt.maxRunes, got, tt.want)
			}
		})
	}
}

func TestFormatPreviewMessagesShowsUserPiStatusAndAnswer(t *testing.T) {
	msgs := []Message{
		{Role: "user", Content: "visible prompt"},
		{Role: "assistant_commentary", Content: "checking tests"},
		{Role: "tool", Content: "Tool: exec"},
		{Role: "tool_result", Content: "stdout"},
		{Role: "thinking", Content: "reasoning"},
		{Role: "assistant", Content: "done"},
	}
	got := FormatPreviewMessages(msgs, 0)
	for _, want := range []string{"User:\nvisible prompt", "Pi status:\nchecking tests", "Pi answer:\ndone"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in preview: %q", want, got)
		}
	}
	for _, hidden := range []string{"Tool:", "stdout", "reasoning"} {
		if strings.Contains(got, hidden) {
			t.Fatalf("preview should hide %q: %q", hidden, got)
		}
	}
}

func TestFormatPreviewMessagesTruncatesVisibleText(t *testing.T) {
	got := FormatPreviewMessages([]Message{{Role: "assistant", Content: "abcdef"}}, 3)
	if got != "Pi answer:\nabc…" {
		t.Fatalf("preview = %q, want truncated answer", got)
	}
}
