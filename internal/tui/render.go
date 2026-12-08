package tui

import (
	"context"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

func drawBox(screen tcell.Screen, r rect, title string, focused bool, filter string) {
	if r.w <= 0 || r.h <= 0 {
		return
	}
	borderStyle := tcell.StyleDefault
	if focused {
		borderStyle = borderStyle.Bold(true)
	} else {
		borderStyle = borderStyle.Dim(true)
	}
	h := tcell.RuneHLine
	v := tcell.RuneVLine
	ul := tcell.RuneULCorner
	ur := tcell.RuneURCorner
	ll := tcell.RuneLLCorner
	lr := tcell.RuneLRCorner
	for x := r.x + 1; x < r.x+r.w-1; x++ {
		screen.SetContent(x, r.y, h, nil, borderStyle)
		screen.SetContent(x, r.y+r.h-1, h, nil, borderStyle)
	}
	for y := r.y + 1; y < r.y+r.h-1; y++ {
		screen.SetContent(r.x, y, v, nil, borderStyle)
		screen.SetContent(r.x+r.w-1, y, v, nil, borderStyle)
	}
	screen.SetContent(r.x, r.y, ul, nil, borderStyle)
	screen.SetContent(r.x+r.w-1, r.y, ur, nil, borderStyle)
	screen.SetContent(r.x, r.y+r.h-1, ll, nil, borderStyle)
	screen.SetContent(r.x+r.w-1, r.y+r.h-1, lr, nil, borderStyle)

	titleStyle := tcell.StyleDefault.Reverse(true)
	if focused {
		titleStyle = titleStyle.Bold(true)
		title = "> " + title + " <"
	} else {
		title = " " + title + " "
	}
	maxTitleWidth := max(0, r.w-2)
	title = truncate(title, maxTitleWidth)
	titleWidth := displayWidth(title)
	titleX := r.x + 1
	if maxTitleWidth > 0 {
		titleX = r.x + 1 + max(0, (maxTitleWidth-titleWidth)/2)
	}
	writeText(screen, titleX, r.y, title, titleStyle)

	if filter != "" && r.h >= 2 {
		hint := "/" + filter
		writeText(screen, r.x+1, r.y+r.h-1, truncate(hint, r.w-2), borderStyle.Dim(true))
	}
}

func drawList(screen tcell.Screen, r rect, rows []row) {
	if r.h < 3 || r.w < 4 {
		return
	}
	innerH := r.h - 2
	innerW := r.w - 2
	for i := 0; i < innerH; i++ {
		y := r.y + 1 + i
		if i >= len(rows) {
			writeText(screen, r.x+1, y, padRight("", innerW), tcell.StyleDefault)
			continue
		}
		row := rows[i]
		style := tcell.StyleDefault
		if row.bold {
			style = style.Bold(true)
		}
		if row.selected {
			style = style.Reverse(true)
			if row.focused {
				style = style.Bold(true)
			} else {
				style = style.Dim(true)
			}
		} else if row.dim {
			style = style.Dim(true)
		}
		x := r.x + 1
		if row.sessionRow {
			drawMark(screen, x, y, row.mark, row.ascii, style)
			x++
		}
		width := r.x + 1 + innerW - x
		writeText(screen, x, y, padRight(truncate(row.label, width), width), style)
	}
}

func drawPreview(screen tcell.Screen, r rect, lines []string, scroll int, lineAttrs map[int]tcell.Style) {
	if r.h < 3 || r.w < 4 {
		return
	}
	innerH := r.h - 2
	innerW := r.w - 2
	scroll = clamp(scroll, 0, max(0, len(lines)-innerH))
	for i := 0; i < innerH; i++ {
		y := r.y + 1 + i
		idx := scroll + i
		if idx >= len(lines) {
			writeText(screen, r.x+1, y, padRight("", innerW), tcell.StyleDefault)
			continue
		}
		line := padRight(truncate(lines[idx], innerW), innerW)
		style := tcell.StyleDefault
		if attr, ok := lineAttrs[idx]; ok {
			style = attr
		}
		writeText(screen, r.x+1, y, line, style)
	}
}

type statusSegment struct {
	text  string
	style tcell.Style
}

type statusToken struct {
	text  string
	style tcell.Style
}

type statusLine struct {
	groups    []statusToken
	right     string
	rightBold bool
}

func buildStatusLines(width int, left []statusSegment, right string, rightBold bool) []statusLine {
	tokens := buildStatusTokens(left)
	lines := packStatusLines(width, tokens)
	if width <= 0 {
		lines = []statusLine{{}}
	}
	if right != "" && width > 0 {
		rightWidth := displayWidth(right)
		maxLeft := width - rightWidth
		if maxLeft < 0 {
			maxLeft = 0
		}
		if len(lines) > 0 && lineWidthGroups(lines[len(lines)-1].groups) > maxLeft {
			lines = packStatusLines(maxLeft, tokens)
		}
	}
	if len(lines) == 0 {
		lines = []statusLine{{}}
	}
	lines[len(lines)-1].right = right
	lines[len(lines)-1].rightBold = rightBold
	return lines
}

func buildStatusTokens(segments []statusSegment) []statusToken {
	tokens := []statusToken{}
	for _, seg := range segments {
		for _, group := range splitStatusGroups(seg.text) {
			if group == "" {
				continue
			}
			tokens = append(tokens, statusToken{text: group, style: seg.style})
		}
	}
	return tokens
}

func splitStatusGroups(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	groups := []string{}
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] != ' ' {
			continue
		}
		j := i
		for j < len(text) && text[j] == ' ' {
			j++
		}
		if j-i >= 2 {
			group := strings.TrimSpace(text[start:i])
			if group != "" {
				groups = append(groups, group)
			}
			start = j
		}
		i = j - 1
	}
	if start < len(text) {
		group := strings.TrimSpace(text[start:])
		if group != "" {
			groups = append(groups, group)
		}
	}
	return groups
}

func packStatusLines(width int, tokens []statusToken) []statusLine {
	if width <= 0 {
		return []statusLine{{}}
	}
	lines := []statusLine{}
	var current statusLine
	curWidth := 0

	for _, tok := range tokens {
		if tok.text == "" {
			continue
		}
		tokenWidth := displayWidth(tok.text)
		if tokenWidth == 0 {
			continue
		}
		if tokenWidth > width {
			if len(current.groups) > 0 {
				lines = append(lines, current)
				current = statusLine{}
				curWidth = 0
			}
			lines = append(lines, statusLine{groups: []statusToken{tok}})
			continue
		}

		addWidth := tokenWidth
		if len(current.groups) > 0 {
			addWidth += 2
		}
		if curWidth+addWidth > width && len(current.groups) > 0 {
			lines = append(lines, current)
			current = statusLine{}
			curWidth = 0
			addWidth = tokenWidth
		}
		current.groups = append(current.groups, tok)
		curWidth += addWidth
	}
	if len(current.groups) > 0 || len(lines) == 0 {
		lines = append(lines, current)
	}
	return lines
}

func lineWidthGroups(groups []statusToken) int {
	if len(groups) == 0 {
		return 0
	}
	width := 0
	for i, tok := range groups {
		if i > 0 {
			width += 2
		}
		width += displayWidth(tok.text)
	}
	return width
}

func drawStatusLinesAt(screen tcell.Screen, lines []statusLine, bottom int) {
	w, h := screen.Size()
	if h <= 0 {
		return
	}
	if len(lines) == 0 {
		lines = []statusLine{{}}
	}
	if len(lines) > h {
		lines = lines[len(lines)-h:]
	}

	baseStyle := tcell.StyleDefault.Reverse(true)
	startY := h - len(lines) - bottom
	for i, line := range lines {
		y := startY + i
		writeText(screen, 0, y, padRight("", w), baseStyle)

		spaceLimit := w
		if i == len(lines)-1 && line.right != "" {
			rightText := truncate(line.right, w)
			spaceLimit = max(0, w-displayWidth(rightText))
		}

		x := 0
		for gi, tok := range line.groups {
			if x >= spaceLimit {
				break
			}
			if gi > 0 {
				if x+2 > spaceLimit {
					break
				}
				writeText(screen, x, y, "  ", tok.style)
				x += 2
			}
			text := tok.text
			if displayWidth(text) > spaceLimit-x {
				text = truncate(text, spaceLimit-x)
			}
			if text == "" {
				continue
			}
			writeText(screen, x, y, text, tok.style)
			x += displayWidth(text)
		}

		if line.right != "" {
			rightText := truncate(line.right, w)
			rightX := max(0, w-displayWidth(rightText))
			style := baseStyle
			if line.rightBold {
				style = style.Bold(true)
			}
			writeText(screen, rightX, y, rightText, style)
		}
	}
}

func writeText(screen tcell.Screen, x, y int, text string, style tcell.Style) {
	offset := 0
	for _, ch := range text {
		width := runewidth.RuneWidth(ch)
		if width == 0 {
			continue
		}
		screen.SetContent(x+offset, y, ch, nil, style)
		offset += width
	}
}

func buildWrappedLines(lines []string, width int) []string {
	if width <= 0 {
		return nil
	}
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		for _, w := range wrapText(ln, width) {
			out = append(out, w)
		}
	}
	return out
}

func wrapText(s string, width int) []string {
	return wrapTextContext(context.Background(), s, width)
}

func wrapTextContext(ctx context.Context, s string, width int) []string {
	if width <= 0 {
		return nil
	}
	if s == "" {
		return []string{""}
	}
	out := []string{}
	for _, ln := range strings.Split(s, "\n") {
		if ctx.Err() != nil {
			return nil
		}
		if ln == "" {
			out = append(out, "")
			continue
		}
		var buf strings.Builder
		curWidth := 0
		for offset, ch := range ln {
			if offset&4095 == 0 && ctx.Err() != nil {
				return nil
			}
			chWidth := runewidth.RuneWidth(ch)
			if chWidth == 0 {
				buf.WriteRune(ch)
				continue
			}
			if curWidth+chWidth > width {
				if curWidth == 0 {
					buf.WriteRune(ch)
					out = append(out, buf.String())
					buf.Reset()
					curWidth = 0
					continue
				}
				out = append(out, buf.String())
				buf.Reset()
				curWidth = 0
			}
			buf.WriteRune(ch)
			curWidth += chWidth
		}
		out = append(out, buf.String())
	}
	return out
}

func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(s) <= width {
		return s
	}
	var buf strings.Builder
	curWidth := 0
	for _, ch := range s {
		chWidth := runewidth.RuneWidth(ch)
		if chWidth == 0 {
			buf.WriteRune(ch)
			continue
		}
		if curWidth+chWidth > width {
			break
		}
		buf.WriteRune(ch)
		curWidth += chWidth
	}
	return buf.String()
}

func padRight(s string, width int) string {
	if displayWidth(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-displayWidth(s))
}

func displayWidth(s string) int {
	return runewidth.StringWidth(s)
}

func versionLabel(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		v = "dev"
	}
	if strings.EqualFold(v, "dev") {
		return v
	}
	if strings.HasPrefix(strings.ToLower(v), "v") {
		return v
	}
	return "v" + v
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
