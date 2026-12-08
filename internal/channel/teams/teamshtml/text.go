package teamshtml

import (
	"html"
	"regexp"
	"strings"
)

var (
	tagPattern            = regexp.MustCompile(`(?s)<[^>]*>`)
	horizontalRulePattern = regexp.MustCompile(`(?i)<hr\s*/?>`)
	lineBreakPattern      = regexp.MustCompile(`(?i)<br\s*/?>`)
	tableCellPattern      = regexp.MustCompile(`(?i)</(?:th|td)>`)
	tableRowPattern       = regexp.MustCompile(`(?i)</tr>`)
	blockClosePattern     = regexp.MustCompile(`(?i)</(?:p|div|li|pre|table|blockquote)>`)
)

func PlainTextFromTeamsHTML(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = replaceMatched(horizontalRulePattern, content, "\n———\n")
	content = replaceMatched(lineBreakPattern, content, "\n")
	content = replaceMatched(tableCellPattern, content, "\t")
	content = replaceMatched(tableRowPattern, content, "\n")
	content = blockClosePattern.ReplaceAllString(content, "\n")
	content = tagPattern.ReplaceAllString(content, "")
	content = strings.TrimSpace(html.UnescapeString(content))
	if !strings.Contains(content, "\n") {
		return content
	}
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	return strings.Join(lines, "\n")
}

func replaceMatched(pattern *regexp.Regexp, content, replacement string) string {
	// ReplaceAllString allocates even when the pattern does not match.
	if !pattern.MatchString(content) {
		return content
	}
	return pattern.ReplaceAllString(content, replacement)
}
