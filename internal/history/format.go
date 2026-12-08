package history

import "strings"

func FormatPreviewMessages(msgs []Message, maxLen int) string {
	var b strings.Builder
	wrote := false
	for _, msg := range msgs {
		label := previewRoleLabel(msg.Role)
		if label == "" {
			continue
		}
		text := strings.TrimSpace(msg.Content)
		if text == "" {
			continue
		}
		if wrote {
			b.WriteString("\n\n")
		}
		b.WriteString(label)
		b.WriteString(":\n")
		if maxLen > 0 {
			text = truncateRunes(text, maxLen)
		}
		b.WriteString(text)
		wrote = true
	}
	return strings.TrimSpace(b.String())
}

func previewRoleLabel(role string) string {
	switch role {
	case "user":
		return "User"
	case "assistant":
		return "Pi answer"
	case "assistant_commentary":
		return "Pi status"
	default:
		return ""
	}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}
