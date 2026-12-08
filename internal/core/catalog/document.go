package catalog

import (
	"fmt"
	"strings"
)

// RichDoc follows the cxp channel.RichDoc structure. A channel adapter
// owns rendering, multipart headers, mentions and attachment encoding.
type RichDoc struct {
	Label       string
	Markdown    string
	Math        bool
	Mention     bool
	ReplyTo     string
	Files       []FileRef
	FooterLabel string
	Footer      string
	Notes       []Note
}

// Note is a closing line, optionally preceded by a separator.
type Note struct {
	Label           string
	Text            string
	SeparatorBefore bool
}

// FileKind classifies an attachment.
type FileKind int

const (
	FileDoc FileKind = iota
	FileImage
	FileVoice
	FileUnsupported
)

// FileRef identifies an attachment already uploaded by the adapter.
type FileRef struct {
	Kind         FileKind
	Name         string
	Size         int64
	ContentType  string
	Ref          string
	AttachmentID string
	URL          string
	Note         string
}

const (
	helperLabel ID = "label.helper"
	answerLabel ID = "label.answer"
	statusLabel ID = "label.status"
	userLabel   ID = "label.user"
	finished    ID = "footer.finished"
)

// Render places the message in its document field. Use Format when
// composing several message fragments into one document.
func (c *Catalog) Render(id ID, args ...any) (RichDoc, error) {
	m, ok := c.entries[id]
	if !ok {
		return RichDoc{}, fmt.Errorf("catalog: unknown message %q", id)
	}
	text, err := m.format(args)
	if err != nil {
		return RichDoc{}, err
	}
	switch m.Role {
	case helperRole:
		return RichDoc{Label: c.literal(helperLabel), Markdown: text}, nil
	case statusRole:
		return RichDoc{Label: c.literal(statusLabel), Markdown: text}, nil
	case labelRole:
		return RichDoc{Label: text}, nil
	case footerRole:
		return RichDoc{FooterLabel: c.literal(helperLabel), Footer: text}, nil
	case noteRole:
		return RichDoc{Notes: []Note{{Label: c.literal(helperLabel), Text: text, SeparatorBefore: true}}}, nil
	case bodyRole:
		return RichDoc{Markdown: text}, nil
	}
	return RichDoc{}, fmt.Errorf("catalog: unknown document role %q for %s", m.Role, id)
}

// Answer wraps an agent answer with the completion footer.
func (c *Catalog) Answer(markdown string) RichDoc {
	return RichDoc{Label: c.literal(answerLabel), Markdown: markdown, Math: true,
		FooterLabel: c.literal(helperLabel), Footer: c.literal(finished)}
}

// Status wraps agent-authored progress and permits its TeX to render.
func (c *Catalog) Status(markdown string) RichDoc {
	return RichDoc{Label: c.literal(statusLabel), Markdown: markdown, Math: true}
}

// User wraps a local prompt mirrored to the work chat.
func (c *Catalog) User(markdown string) RichDoc {
	return RichDoc{Label: c.literal(userLabel), Markdown: markdown}
}

// Reconnecting follows cxp internal/core/engine/render.go:130.
func (c *Catalog) Reconnecting(message, code string) RichDoc {
	message, code = strings.TrimSpace(message), strings.TrimSpace(code)
	if message == "" {
		message = c.literal("status.reconnect-default")
	}
	lines := []string{c.literal("status.reconnect")}
	if !strings.EqualFold(message, lines[0]) {
		lines = append(lines, "", message)
	}
	if code != "" {
		lines = append(lines, fmt.Sprintf(c.literal("status.reconnect-reason"), code))
	}
	return RichDoc{Label: c.literal(statusLabel), Markdown: strings.Join(lines, "\n")}
}

func (c *Catalog) literal(id ID) string {
	return c.entries[id].Text
}
