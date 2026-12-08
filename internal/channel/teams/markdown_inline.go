package teams

import (
	"html"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

func esc(s string) string { return html.EscapeString(s) }

// inlineLines renders text with each line break as <br>, keeping leading
// indentation as &nbsp;.
func inlineLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = lineHTML(line)
	}
	return strings.Join(lines, "<br>")
}

// lineHTML renders one line, its leading indentation as &nbsp; (tab = 4).
func lineHTML(line string) string {
	indent, index := lineIndentAndIndex(line)
	prefix := strings.Repeat("&nbsp;", indent)
	if index == len(line) {
		return prefix
	}
	return prefix + inline(line[index:])
}

func inline(text string) string { return inlineDepth(text, 0) }

func inlineDepth(text string, depth int) string {
	if depth > 8 {
		return esc(text)
	}
	spans := newSpanScan(text)
	links := linkScan{text: text}
	var out strings.Builder
	plain := 0
	for i := 0; i < len(text); {
		if rendered, next, ok := inlineToken(text, spans, &links, i, depth); ok {
			out.WriteString(esc(text[plain:i]))
			out.WriteString(rendered)
			i, plain = next, next
			continue
		}
		r, size := runeAt(text, i)
		if r == utf8.RuneError && size == 1 {
			out.WriteString(esc(text[plain:i]))
			out.WriteRune(r)
			plain = i + size
		}
		i += size
	}
	out.WriteString(esc(text[plain:]))
	return out.String()
}

func inlineToken(text string, spans *spanScan, links *linkScan, i, depth int) (string, int, bool) {
	if rendered, next, ok := renderInline(text, spans, links, i, depth); ok {
		return rendered, next, true
	}
	if rendered, next, ok := bareURL(text, i); ok {
		return rendered, next, true
	}
	return renderEmphasis(text, spans, i, depth)
}

func renderInline(text string, spans *spanScan, links *linkScan, i, depth int) (string, int, bool) {
	switch text[i] {
	case '\\':
		if r, size := runeAt(text, i+1); r != utf8.RuneError && isEscapable(r) {
			return esc(string(r)), i + 1 + size, true
		}
	case '`':
		run := delimRun(text, i, '`')
		if end := findBacktickRun(text, i+run, run); end >= 0 {
			return "<code>" + esc(text[i+run:end]) + "</code>", end + run, true
		}
	case '~', '*', '_':
		if end, ok := doubleDelimiter(text, spans, i); ok {
			tag := "strong"
			if text[i] == '~' {
				tag = "s"
			}
			return "<" + tag + ">" + inlineDepth(text[i+2:end], depth+1) + "</" + tag + ">", end + 2, true
		}
	case '!':
		if strings.HasPrefix(text[i:], "![") {
			return links.inlineImage(i, depth)
		}
	case '[':
		return links.inlineLink(i, depth)
	case '<':
		return autolink(text, i)
	}
	return "", i, false
}

func doubleDelimiter(text string, spans *spanScan, i int) (int, bool) {
	if i+1 >= len(text) || text[i+1] != text[i] || text[i] == '_' && !canOpenEmphasis(text, i, '_') {
		return 0, false
	}
	end := spans.findDelim(i+2, text[i:i+2])
	return end, end >= 0
}

func renderEmphasis(text string, spans *spanScan, i, depth int) (string, int, bool) {
	if (text[i] != '*' && text[i] != '_') || !canOpenEmphasis(text, i, text[i]) {
		return "", i, false
	}
	if i+1 < len(text) && text[i+1] == text[i] {
		return esc(text[i : i+2]), i + 2, true
	}
	if end := spans.findEmphasisClose(i+1, text[i]); end >= 0 {
		return "<em>" + inlineDepth(text[i+1:end], depth+1) + "</em>", end + 1, true
	}
	return "", i, false
}

// inlineLink renders [label](dest). A local path becomes code; a safe URL
// becomes an anchor followed by the URL itself, unless the label already is
// the URL (or it is a compact Teams chat link); anything else is shown as
// "label (dest)" text.
func (s *linkScan) inlineLink(start, depth int) (string, int, bool) {
	text := s.text
	labelEnd, destEnd, dest := s.destination(start + 1)
	if dest == "" {
		return "", start, false
	}

	label := text[start+1 : labelEnd]
	if isLocalPathLink(dest) {
		return "<code>" + esc(localLinkTarget(dest)) + "</code>", destEnd + 1, true
	}
	labelHTML := inlineDepth(label, depth+1)
	if href, ok := safeURL(dest); ok {
		rendered := `<a href="` + esc(href) + `">` + labelHTML + `</a>`
		if strings.TrimSpace(label) != dest && !isCompactChatLink(label, href) {
			rendered += " (" + esc(dest) + ")"
		}
		return rendered, destEnd + 1, true
	}
	return labelHTML + " (" + esc(dest) + ")", destEnd + 1, true
}

// inlineImage renders ![alt](dest) as text: "Image: " and a link.
func (s *linkScan) inlineImage(start, depth int) (string, int, bool) {
	text := s.text
	labelEnd, destEnd, dest := s.destination(start + 2)
	if dest == "" {
		return "", start, false
	}

	alt := strings.TrimSpace(text[start+2 : labelEnd])
	labelHTML := inlineDepth(alt, depth+1)
	if alt == "" {
		labelHTML = esc(dest)
	}
	if isLocalPathLink(dest) {
		return "Image: <code>" + esc(localLinkTarget(dest)) + "</code>", destEnd + 1, true
	}
	if href, ok := safeURL(dest); ok && isHTTPURL(href) {
		rendered := `Image: <a href="` + esc(href) + `">` + labelHTML + `</a>`
		if alt != dest {
			rendered += " (" + esc(dest) + ")"
		}
		return rendered, destEnd + 1, true
	}
	return "Image: " + labelHTML + " (" + esc(dest) + ")", destEnd + 1, true
}

func autolink(text string, start int) (string, int, bool) {
	endRel := strings.IndexByte(text[start+1:], '>')
	if endRel < 0 {
		return "", start, false
	}
	end := start + 1 + endRel
	if href, ok := safeURL(text[start+1 : end]); ok {
		e := esc(href)
		return `<a href="` + e + `">` + e + `</a>`, end + 1, true
	}
	return "", start, false
}

func bareURL(text string, start int) (string, int, bool) {
	if !hasBareURLPrefix(text, start) {
		return "", start, false
	}
	end := endBareURL(text, start)
	trimmed := strings.TrimRight(text[start:end], ".,;:!?")
	trimmed = trimUnmatchedClosers(trimmed, "(", ")")
	trimmed = trimUnmatchedClosers(trimmed, "[", "]")
	if href, ok := safeURL(trimmed); ok {
		e := esc(href)
		return `<a href="` + e + `">` + e + `</a>`, start + len(trimmed), true
	}
	return "", start, false
}

func hasBareURLPrefix(text string, start int) bool {
	switch text[start] {
	case 'h', 'H', 'm', 'M':
	default:
		return false
	}
	if !canStartBareURL(text, start) {
		return false
	}
	// Lower only the first runes: ToLower maps rune by rune, and lowering
	// the whole rest at every position made long lines quadratic.
	head := text[start:]
	for i, n := 0, 0; i < len(head); n++ {
		if n == len("https://") {
			head = head[:i]
			break
		}
		_, size := utf8.DecodeRuneInString(head[i:])
		i += size
	}
	lower := strings.ToLower(head)
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "mailto:")
}

func endBareURL(text string, end int) int {
	for end < len(text) {
		r, size := runeAt(text, end)
		if r == utf8.RuneError || unicode.IsSpace(r) || unicode.IsControl(r) || r == '<' || r == '>' || r == '"' {
			break
		}
		end += size
	}
	return end
}

func trimUnmatchedClosers(text, open, close string) string {
	if !strings.HasSuffix(text, close) {
		return text
	}
	excess := strings.Count(text, close) - strings.Count(text, open)
	for excess > 0 && strings.HasSuffix(text, close) {
		text = text[:len(text)-1]
		excess--
	}
	return text
}

func canStartBareURL(text string, start int) bool {
	if start <= 0 {
		return true
	}
	if start >= 2 && text[start-1] == '(' && text[start-2] == ']' {
		return false
	}
	prev, _ := runeBefore(text, start)
	if prev == utf8.RuneError {
		return true
	}
	return !(unicode.IsLetter(prev) || unicode.IsDigit(prev) || prev == '_' || prev == '-')
}

// safeURL accepts http(s) URLs with a host and mailto: addresses.
func safeURL(dest string) (string, bool) {
	if strings.ContainsAny(dest, "<>\"") {
		return "", false
	}
	for _, r := range dest {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", false
		}
	}
	parsed, err := url.Parse(dest)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "mailto" {
		return "", false
	}
	if (scheme == "http" || scheme == "https") && parsed.Host == "" {
		return "", false
	}
	if scheme == "mailto" && parsed.Opaque == "" && parsed.Path == "" {
		return "", false
	}
	return dest, true
}

func isCompactChatLink(label string, href string) bool {
	if strings.TrimSpace(label) != compactChatLinkLabel {
		return false
	}
	parsed, err := url.Parse(href)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Scheme, "https") && strings.EqualFold(parsed.Hostname(), "teams.microsoft.com") &&
		strings.HasPrefix(parsed.Path, "/l/chat/")
}

func isHTTPURL(dest string) bool {
	parsed, err := url.Parse(dest)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return scheme == "http" || scheme == "https"
}

// linkDest drops <> around a destination and a trailing title.
func linkDest(dest string) string {
	dest = strings.TrimSpace(dest)
	if strings.HasPrefix(dest, "<") {
		if end := strings.IndexByte(dest, '>'); end > 0 {
			return dest[1:end]
		}
	}
	fields := strings.Fields(dest)
	if len(fields) == 1 {
		return fields[0]
	}
	if len(fields) > 1 && (strings.HasPrefix(fields[1], `"`) || strings.HasPrefix(fields[1], `'`) || strings.HasPrefix(fields[1], "(")) {
		return fields[0]
	}
	return dest
}

func delimRun(text string, start int, delim byte) int {
	n := 0
	for start+n < len(text) && text[start+n] == delim {
		n++
	}
	return n
}

// findBacktickRun finds the next run of at least run backticks.
func findBacktickRun(text string, start int, run int) int {
	if start > len(text) {
		return -1
	}
	if i := strings.Index(text[start:], strings.Repeat("`", run)); i >= 0 {
		return start + i
	}
	return -1
}

// spanScan finds the closing delimiters of inline spans in one text. It
// knows where the last possible closer of each delimiter is, so a search
// that cannot succeed stops at once instead of scanning to the end: an
// unclosed "*" before every word made a line quadratic.
type spanScan struct {
	text string
	last map[string]int // delimiter -> last index it can close at, or -1
}

func newSpanScan(text string) *spanScan {
	sc := &spanScan{text: text, last: map[string]int{"*": -1, "_": -1}}
	for _, d := range []string{"~~", "**", "__"} {
		sc.last[d] = strings.LastIndex(text, d)
	}
	for _, d := range []byte{'*', '_'} {
		for i := strings.LastIndexByte(text, d); i >= 0; i = strings.LastIndexByte(text[:i], d) {
			if canCloseEmphasis(text, i, d) {
				sc.last[string(d)] = i
				break
			}
		}
	}
	return sc
}

func (sc *spanScan) findDelim(start int, delim string) int {
	text := sc.text
	if sc.last[delim] < start {
		return -1
	}
	for i := start; i < len(text); {
		if text[i] == '\\' {
			if _, size := runeAt(text, i+1); size > 0 {
				i += 1 + size
				continue
			}
			i++
			continue
		}
		if text[i] == '`' {
			run := delimRun(text, i, '`')
			if end := findBacktickRun(text, i+run, run); end >= 0 {
				i = end + run
				continue
			}
		}
		if strings.HasPrefix(text[i:], delim) {
			return i
		}
		if next, ok := sc.skipNestedSpan(i, delim); ok {
			i = next
			continue
		}
		if _, size := runeAt(text, i); size <= 0 {
			i++
		} else {
			i += size
		}
	}
	return -1
}

func (sc *spanScan) findEmphasisClose(start int, delim byte) int {
	text := sc.text
	if sc.last[string(delim)] < start {
		return -1
	}
	for i := start; i < len(text); {
		if text[i] == '\\' {
			if _, size := runeAt(text, i+1); size > 0 {
				i += 1 + size
				continue
			}
			i++
			continue
		}
		if text[i] == '`' {
			run := delimRun(text, i, '`')
			if end := findBacktickRun(text, i+run, run); end >= 0 {
				i = end + run
				continue
			}
		}
		if next, ok := sc.skipNestedSpan(i, string(delim)); ok {
			i = next
			continue
		}
		if text[i] != delim {
			if _, size := runeAt(text, i); size <= 0 {
				i++
			} else {
				i += size
			}
			continue
		}
		if i+1 < len(text) && text[i+1] == delim {
			i += 2
			continue
		}
		if canCloseEmphasis(text, i, delim) {
			return i
		}
		i++
	}
	return -1
}

func (sc *spanScan) skipNestedSpan(index int, target string) (int, bool) {
	text := sc.text
	for _, delim := range []string{"~~", "**", "__", "*", "_"} {
		if delim == target || !strings.HasPrefix(text[index:], delim) {
			continue
		}
		if delim == "__" && !canOpenEmphasis(text, index, '_') {
			continue
		}
		if delim == "*" || delim == "_" {
			if !canOpenEmphasis(text, index, delim[0]) {
				continue
			}
			if end := sc.findEmphasisClose(index+1, delim[0]); end >= 0 {
				return end + 1, true
			}
			continue
		}
		if end := sc.findDelim(index+len(delim), delim); end >= 0 {
			return end + len(delim), true
		}
	}
	return 0, false
}

func canOpenEmphasis(text string, index int, delim byte) bool {
	prev, _ := runeBefore(text, index)
	next, _ := runeAt(text, index+1)
	if next == utf8.RuneError || unicode.IsSpace(next) {
		return false
	}
	return !(delim == '_' && isAlnum(prev) && isAlnum(next))
}

func canCloseEmphasis(text string, index int, delim byte) bool {
	prev, _ := runeBefore(text, index)
	next, _ := runeAt(text, index+1)
	if prev == utf8.RuneError || unicode.IsSpace(prev) {
		return false
	}
	return !(delim == '_' && isAlnum(prev) && isAlnum(next))
}

func isEscapable(r rune) bool { return strings.ContainsRune(`\`+"`*{}_[]<>()#+-.!|~", r) }

func isLocalPathLink(dest string) bool {
	for _, p := range []string{"file://", "/", "~/", "./", "../", `\\`} {
		if strings.HasPrefix(dest, p) {
			return true
		}
	}
	return len(dest) >= 3 && ((dest[0] >= 'a' && dest[0] <= 'z') || (dest[0] >= 'A' && dest[0] <= 'Z')) &&
		dest[1] == ':' && (dest[2] == '/' || dest[2] == '\\')
}

// localLinkTarget shows a local link as a slash path.
func localLinkTarget(dest string) string {
	target := dest
	if strings.HasPrefix(dest, "file://") {
		if parsed, err := url.Parse(dest); err == nil {
			target = parsed.Path
			if host := parsed.Host; host != "" && host != "localhost" {
				target = "//" + host + target
			} else if len(target) >= 4 && target[0] == '/' && target[2] == ':' && (target[3] == '/' || target[3] == '\\') {
				target = target[1:]
			}
			if parsed.Fragment != "" {
				target += "#" + parsed.Fragment
			}
		}
	}
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	return strings.ReplaceAll(target, "\\", "/")
}

func runeAt(text string, index int) (rune, int) {
	if index >= len(text) {
		return utf8.RuneError, 0
	}
	return utf8.DecodeRuneInString(text[index:])
}

func runeBefore(text string, index int) (rune, int) {
	if index <= 0 {
		return utf8.RuneError, 0
	}
	return utf8.DecodeLastRuneInString(text[:index])
}

func isAlnum(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r))
}
