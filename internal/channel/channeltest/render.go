package channeltest

import (
	"context"
	"fmt"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
)

const (
	maxFakeMarkdownBytes = 1 << 20
	maxFakeDocEntries    = 1 << 10
	partHeaderRoom       = 32
	minFakePartRoom      = 16
)

// Render emits plain text to expose part boundaries and visible hashes in tests.
func (f *Fake) Render(_ context.Context, doc channel.RichDoc) ([]channel.Part, error) {
	caps := f.Caps()
	unit := caps.SizeUnit
	room := caps.PartLimit() - unit.Count(doc.Label) - partHeaderRoom
	if room < minFakePartRoom {
		return nil, fmt.Errorf("channeltest: part limit %d too small for label", caps.PartLimit())
	}
	if len(doc.Markdown) > maxFakeMarkdownBytes || len(doc.Notes) > maxFakeDocEntries || len(doc.Files) > maxFakeDocEntries {
		return nil, fixtureFull("rendered document")
	}
	chunks := splitMarkdown(doc.Markdown, room, unit)
	parts := make([]channel.Part, len(chunks))
	for i, chunk := range chunks {
		label := doc.Label
		if len(chunks) > 1 {
			label += fmt.Sprintf(" [part %d/%d]", i+1, len(chunks))
		}
		body := label + ":\n" + chunk
		if i == len(chunks)-1 {
			body += documentTail(doc)
		}
		size := unit.Count(body)
		if size > caps.PartLimit() {
			return nil, &channel.Rejected{Permanent: true, Err: fmt.Errorf("rendered part exceeds limit %d", caps.PartLimit())}
		}
		p := channel.Part{Index: i + 1, Count: len(chunks), Body: body, Hash: channel.TextHash(body), Size: size}
		if i == 0 {
			p.Mention, p.ReplyTo = doc.Mention, doc.ReplyTo
			if caps.Identity == channel.IdentityBot {
				p.Mention = p.Mention && caps.Mentions
				if !caps.Quotes {
					p.ReplyTo = ""
				}
			}
		}
		parts[i] = p
	}
	return parts, nil
}

func splitMarkdown(markdown string, room int, unit channel.SizeUnit) []string {
	var chunks []string
	var cur strings.Builder
	curSize := 0
	for _, line := range strings.Split(markdown, "\n") {
		lineSize := unit.Count(line)
		if curSize > 0 && curSize+1+lineSize > room {
			chunks = append(chunks, cur.String())
			cur.Reset()
			curSize = 0
		}
		for lineSize > room {
			n := prefixBytes(line, room, unit)
			chunks = append(chunks, line[:n])
			line = line[n:]
			lineSize -= room
		}
		if curSize > 0 {
			cur.WriteByte('\n')
			curSize++
		}
		cur.WriteString(line)
		curSize += lineSize
	}
	return append(chunks, cur.String())
}

func prefixBytes(line string, size int, unit channel.SizeUnit) int {
	if unit == channel.SizeBytes {
		return size
	}
	for i := range line {
		if size == 0 {
			return i
		}
		size--
	}
	return len(line)
}

func documentTail(doc channel.RichDoc) string {
	var tail strings.Builder
	for _, n := range doc.Notes {
		if n.SeparatorBefore {
			tail.WriteString("\n---")
		}
		if n.Text != "" {
			tail.WriteString("\n" + n.Label + ": " + n.Text)
		}
	}
	if doc.Footer != "" {
		tail.WriteString("\n" + doc.FooterLabel + ": " + doc.Footer)
	}
	for _, fr := range doc.Files {
		tail.WriteString("\n[file " + fr.Name + "]")
	}
	return tail.String()
}
