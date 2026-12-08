package catalog

import (
	"fmt"
	"strings"
	"unicode"
)

// WorkChatCreated is the first notice in a Work chat created through `new`.
func (c *Catalog) WorkChatCreated(session, directory string) RichDoc {
	text := c.printf("chat.work-created", session)
	if directory = strings.TrimSpace(directory); directory != "" {
		text += c.printf("chat.work-created-directory", directory)
	}
	return RichDoc{Label: c.literal(helperLabel), Markdown: text}
}

// WorkChatReady is the ready notice that follows WorkChatCreated.
func (c *Catalog) WorkChatReady(session, directory, model, effort string) RichDoc {
	lines := []string{
		c.literal("chat.ready-heading"),
		c.literal("chat.ready-instructions"),
		c.literal("chat.ready-status"),
		c.printf("chat.ready-session", session),
		c.printf("chat.ready-project", c.projectLabel(directory)),
	}
	if directory = strings.TrimSpace(directory); directory != "" {
		lines = append(lines, c.printf("chat.ready-directory", directory))
	}
	lines = append(lines, c.literal("chat.ready-commands"), c.literal("chat.ready-details"))
	if model = strings.TrimSpace(model); model == "" {
		_, model, _ = strings.Cut(c.literal("chat.ready-default-model-line"), ": ")
	}
	if effort = strings.TrimSpace(effort); effort == "" {
		_, effort, _ = strings.Cut(c.literal("chat.ready-default-effort-line"), ": ")
	}
	text := c.printf("chat.ready-settings", strings.Join(lines, "\n"), model, effort)
	return RichDoc{Label: c.literal(helperLabel), Markdown: text}
}

// projectLabel preserves how cxp shortens paths in ready notices.
func (c *Catalog) projectLabel(cwd string) string {
	const maxProjectRunes = 64
	p := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(cwd), "\\", "/"), "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	if p == "" && strings.TrimSpace(cwd) != "" {
		p = c.literal("control.project-label.root")
	}
	p = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return -1
		case strings.ContainsRune(`:<>"/\|?*`, r):
			return '-'
		}
		return r
	}, p)
	p = strings.Trim(strings.Join(strings.Fields(p), " "), " -.")
	if r := []rune(p); len(r) > maxProjectRunes {
		p = strings.TrimSpace(string(r[:maxProjectRunes-3])) + "..."
	}
	if p == "" || p == "untitled" {
		return c.literal("control.project-label.helper-default-directory")
	}
	return p
}

func (c *Catalog) printf(id ID, args ...any) string {
	return fmt.Sprintf(c.literal(id), args...)
}
