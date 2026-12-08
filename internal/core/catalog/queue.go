package catalog

import "strings"

// QueuedBehind identifies the work ahead of a queued request.
type QueuedBehind int

const (
	CurrentWork QueuedBehind = iota
	RunningRequest
)

// Queued acknowledges a request that waits behind other work in the same chat.
func (c *Catalog) Queued(behind QueuedBehind, running string, ahead int) RichDoc {
	head := c.literal("silence.queued-ack.queued-your-request-will-run-when")
	if behind == RunningRequest {
		head = c.literal("silence.queued-ack.queued-your-request-will-run-after")
	}
	switch {
	case ahead == 1:
		head += c.literal("silence.queued-ack.behind-1-other-queued-request")
	case ahead > 1:
		head += c.printf("silence.queued-ack.behind-other-queued-requests", ahead)
	}
	lines := []string{head + "."}
	cancel := c.literal("silence.queued-ack.to-cancel-it-helper-cancel-cancels")
	if behind == RunningRequest {
		if p := promptLine(running); p != "" {
			lines = append(lines, "", c.printf("silence.queued-ack.running-now", p))
		}
		cancel += c.literal("silence.queued-ack.to-interrupt-the-running-one-helper")
	}
	lines = append(lines, "", cancel)
	return RichDoc{Label: c.literal(helperLabel), Markdown: strings.Join(lines, "\n")}
}

// promptLine keeps the quoted input on one line and leaves backticks inert.
func promptLine(p string) string {
	const maxPromptRunes = 180
	p = strings.ReplaceAll(strings.Join(strings.Fields(p), " "), "`", "'")
	if r := []rune(p); len(r) > maxPromptRunes {
		p = strings.TrimSpace(string(r[:maxPromptRunes-1])) + "…"
	}
	return p
}
