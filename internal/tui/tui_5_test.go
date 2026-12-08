package tui

import (
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func TestBuildPreviewLinesForChildSession(t *testing.T) {
	state := newTestState(nil)
	project := history.Project{Path: "/tmp/project"}
	session := &history.Session{SessionID: "sess-1"}
	child := &history.ChildSession{SessionID: "agent-1", ParentSessionID: "sess-1"}

	lines := buildPreviewLines(project, session, child, false, state, "preview", Options{})
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Fork:") {
		t.Fatalf("expected child header, got %q", joined)
	}
	if !strings.Contains(joined, "Parent: sess-1") {
		t.Fatalf("expected parent id, got %q", joined)
	}
}

func BenchmarkBuildWrappedLinesLargePreview(b *testing.B) {
	var preview strings.Builder
	payload := strings.Repeat("preview payload ", 16)
	for index := 0; index < 8800; index++ {
		preview.WriteString("Pi answer:\n")
		preview.WriteString(payload)
		preview.WriteString("\n\n")
	}
	lines := []string{preview.String()}
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		wrapped := buildWrappedLines(lines, 100)
		if len(wrapped) == 0 {
			b.Fatal("wrapped preview is empty")
		}
	}
}

func readScreenLine(screen tcell.Screen, y int) string {
	w, _ := screen.Size()
	var buf strings.Builder
	for x := 0; x < w; x++ {
		ch, _, _, _ := screen.GetContent(x, y)
		if ch == 0 {
			ch = ' '
		}
		buf.WriteRune(ch)
	}
	return buf.String()
}
