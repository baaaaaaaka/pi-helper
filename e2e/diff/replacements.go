package diff

import (
	"regexp"
	"strings"
)

// Expressions delimit the approved spellings in REPLACEMENTS.md from adjacent product
// identifiers and user content. Comparison against the original is always directional.
var cli = regexp.MustCompile(`(^\$ |<code>|^   (?:stdout|stderr)\| [ ]*)(?:cxp|codex-proxy)([ \t]+[a-z][a-z-]*)`)
var command = regexp.MustCompile(`(<code>|<p>|^   (?:stdout|stderr)\| [ ]*|^   \| )(?:cx|codex)([ \t]+[a-z][a-z-]*)`)
var invocation = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_@/])@codex(\b)`)
var inlineInvocation = regexp.MustCompile(`(?i)<code>@codex</code>`)
var inputCommand = regexp.MustCompile(`^((?:<p>)?(?:@pi[ \t]+)?)(?:cx|codex)([ \t]+[a-z][a-z-]*)`)
var messageHeading = regexp.MustCompile(`^-- <msg:\d+> (owner|coworker|seeded|other-helper|peer-helper|helper)(?: |$)`)
var agentWording = regexp.MustCompile(`\bCodex( (?:answer|finished|status|command|session|is|will|control chat|request|reported|received|can|could|keeps|turn|history|chat|work|to read|starts|threads?|CLI|workspaces|queue|runtime)(?:s?\b)|\.)|\b(?:sent|send|pass|goes|forwarded|submitted|returned) to Codex\b`)
var protectedHTML = regexp.MustCompile(`(?i)<(?:code|pre)\b[^>]*>.*?(?:</code>|</pre>|$)|<[^>]*>`)
var knownAgentName = regexp.MustCompile(`\bCodex\b`)

type contextKind uint8

const (
	metadata contextKind = iota
	frozenContent
	inputContent
	receiptBreak
	receiptContent
	helperContent
	agentOutput
)

func approvedLines(lines []string) []string {
	out := make([]string, len(lines))
	kind := metadata
	for i, line := range lines {
		kind = lineContext(line, kind)
		out[i] = approvedLine(line, kind)
	}
	return out
}

func lineContext(line string, current contextKind) contextKind {
	if strings.HasPrefix(line, "== ") {
		return metadata
	}
	if strings.HasPrefix(line, "-- <msg:") {
		match := messageHeading.FindStringSubmatch(line)
		if match == nil {
			return frozenContent
		}
		switch match[1] {
		case "helper":
			return helperContent
		case "owner", "coworker":
			return inputContent
		default:
			return frozenContent
		}
	}
	if current == inputContent || current == receiptBreak || current == receiptContent {
		return inputContext(line, current)
	}
	if current == frozenContent {
		return current
	}
	if strings.Contains(line, "<strong>🤖 ✅ Codex answer") || strings.Contains(line, "<strong>🤖 ⏳ Codex status") {
		return agentOutput
	}
	return current
}

func inputContext(line string, current contextKind) contextKind {
	switch {
	case strings.HasPrefix(line, "   [version "):
		return inputContent
	case current == inputContent && (line == "   | <hr>" || line == "   | <hr/>"):
		return receiptBreak
	case current == receiptBreak:
		if strings.HasPrefix(line, "   | <p><strong>🔧 Helper:</strong>") {
			return receiptContent
		}
		return inputContent
	}
	return current
}

func approvedLine(line string, kind contextKind) string {
	if strings.HasPrefix(line, "== chat ") || strings.HasPrefix(line, "   title was: ") {
		return strings.Replace(line, `"🏠 Codex Control - `, `"🏠 Pi Control - `, 1)
	}
	if strings.HasPrefix(line, "-- \"Codex finished\" notices,") {
		return strings.Replace(line, "Codex finished", "Pi finished", 1)
	}
	switch kind {
	case frozenContent, receiptBreak:
		return line
	case inputContent:
		return replaceInput(line)
	case agentOutput:
		return strings.NewReplacer(
			"<strong>🤖 ✅ Codex answer", "<strong>🤖 ✅ Pi answer",
			"<strong>🤖 ⏳ Codex status", "<strong>🤖 ⏳ Pi status",
			"<strong>🔧 Helper:</strong> ✅ Codex finished responding.", "<strong>🔧 Helper:</strong> ✅ Pi finished responding.",
			"<!-- codex-helper-outbox:", "<!-- pih-outbox:",
		).Replace(line)
	}
	line = strings.ReplaceAll(line, "<!-- codex-helper-outbox:", "<!-- pih-outbox:")
	if kind != helperContent && kind != receiptContent && !isGeneratedLine(line) {
		return line
	}
	line = cli.ReplaceAllString(line, "${1}pih${2}")
	line = command.ReplaceAllString(line, "${1}pi${2}")
	line = inlineInvocation.ReplaceAllString(line, "<code>@pi</code>")
	return mapVisibleText(line, replaceAgentWording)
}

func mapVisibleText(line string, replace func(string) string) string {
	var out strings.Builder
	at := 0
	for _, span := range protectedHTML.FindAllStringIndex(line, -1) {
		out.WriteString(replace(line[at:span[0]]))
		out.WriteString(line[span[0]:span[1]])
		at = span[1]
	}
	out.WriteString(replace(line[at:]))
	return out.String()
}

func isGeneratedLine(line string) bool {
	for _, prefix := range [...]string{"$ cxp ", "$ codex-proxy ", "   stdout| ", "   stderr| ", "   text: "} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return strings.HasPrefix(line, "<p><strong>🤖 ") || strings.HasPrefix(line, "<p><strong>✅ Codex finished") ||
		strings.HasPrefix(line, "Model: Codex account default") || strings.HasPrefix(line, "Codex is reconnecting")
}

func replaceInput(line string) string {
	const bodyPrefix = "   | "
	text, ok := strings.CutPrefix(line, bodyPrefix)
	if !ok {
		return line
	}
	text = mapVisibleText(text, replaceInvocation)
	text = inputCommand.ReplaceAllString(text, "${1}pi${2}")
	return bodyPrefix + text
}

func replaceInvocation(text string) string {
	return invocation.ReplaceAllString(text, "${1}@pi${2}")
}

func replaceAgentWording(text string) string {
	text = strings.ReplaceAll(text, "Model: Codex account default", "Model: Pi default")
	text = strings.ReplaceAll(text, "(New Agent)", "(New Session)")
	text = strings.ReplaceAll(text, "codex update now", "pi update now")
	text = replaceInvocation(text)
	return agentWording.ReplaceAllStringFunc(text, func(m string) string {
		return knownAgentName.ReplaceAllString(m, "Pi")
	})
}
