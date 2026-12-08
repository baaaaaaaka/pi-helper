package scenarios

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp chats/r36_chunking_test.go
// R-36 / R-1 / R-6: a final of a 200-row table plus ~100 KB of prose is
// split so that no Teams message exceeds 32 KiB of HTML, every table part
// repeats the header, parts are labelled and in order, nothing is lost or
// duplicated, and the owner is notified once: by one control-chat @mention
// (no webhook configured), never by an @mention on a part (M3 decision).
func TestR36_LongAnswerIsChunked(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "chats", "R-36", harness.Options{
		Guarantees: []string{"R-36", "R-1", "R-2", "R-6", "UX:附录A/消息"},
		Title:      "200-row table + 100 KB prose: parts <= 32 KiB, headers repeated, in order, complete, owner notified once",
		Budget:     120 * time.Second,
	})
	tok := s.Token("long")
	answer := longAnswer(tok)
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "r36")
	promptSeq := s.Graph.LastSeq()
	enqueue(s, fakemodel.Text(answer))
	post(s, work.ID, "Write the long report "+tok)
	lastRow := fmt.Sprintf("ROW%03d-%s", 199, tok)
	lastProse := fmt.Sprintf("PROSE%04d-%s", proseParas-1, tok)
	s.WaitFor("all parts posted", 90*time.Second, func() (bool, string) {
		return len(s.SUTMessagesContaining(work.ID, lastRow)) > 0 && len(s.SUTMessagesContaining(work.ID, lastProse)) > 0, "last row/paragraph not visible yet"
	})
	awaitMessage(s, control.ID, "Write the long report "+tok)
	modelCount(s, 1)
	checkChunks(s, work.ID, control.ID, tok, promptSeq)
}

func checkChunks(s *scenario, workID, controlID, tok string, promptSeq int64) {
	c := summarizeChunks(s.SUTMessages(workID), tok)
	s.Note("parts=%d largest=%d bytes labels=%v", c.parts, c.maxBytes, c.labels)
	s.Check("R-36 no part exceeds 32 KiB of HTML", c.parts > 1 && c.over == 0, "every part <= 32768 bytes", fmt.Sprintf("%d parts, %d over, largest %d", c.parts, c.over, c.maxBytes))
	s.Check("R-36 every table part repeats the header", c.headerMissing == 0, "0 table parts without header", fmt.Sprint(c.headerMissing))
	controlMentions := 0
	for _, m := range s.SUTMessages(controlID) {
		if m.RequestSeq > promptSeq && len(m.Mentions) > 0 {
			controlMentions++
		}
	}
	s.Check("R-36 no part @mentions the owner; one control-chat @mention for the final", c.mentions == 0 && controlMentions == 1, "0 part mentions, 1 control-chat mention",
		fmt.Sprintf("%d part mentions (%d <at> tags), %d control-chat mentions; last part ends: %q", c.mentions, c.atTags, controlMentions, c.tail))
	s.Check("R-36 parts are labelled", len(c.labels) == c.parts, "a part label on every part", fmt.Sprintf("%d labels for %d parts", len(c.labels), c.parts))
	checkSentinels(s, c.seq)
}

const maxChunkBytes = 32 * 1024
const maxChunkSentinels = 1000

type chunkSummary struct {
	parts, maxBytes, over, mentions, atTags, headerMissing int
	labels, seq                                            []string
	tail                                                   string
}

func summarizeChunks(messages []fakegraph.Message, tok string) chunkSummary {
	var c chunkSummary
	labelRE := regexp.MustCompile(`\[part (\d+)/(\d+)\]|\((\d+)/(\d+)\)`)
	sentRE := regexp.MustCompile(`(ROW\d{3}|PROSE\d{4})-` + regexp.QuoteMeta(tok))
	for _, m := range messages {
		text := m.PlainText()
		if !strings.Contains(text, tok) || (!strings.Contains(text, "ROW") && !strings.Contains(text, "PROSE")) {
			continue
		}
		c.parts++
		c.maxBytes = max(c.maxBytes, len(m.Content))
		if len(m.Content) > maxChunkBytes {
			c.over++
		}
		c.mentions += len(m.Mentions)
		c.atTags += strings.Count(m.Content, "<at ")
		if strings.Contains(text, "ROW") && !strings.Contains(text, "HeaderAlpha") {
			c.headerMissing++
		}
		if l := labelRE.FindString(text); l != "" {
			c.labels = append(c.labels, l)
		}
		for _, sm := range sentRE.FindAllStringSubmatch(text, maxChunkSentinels) {
			c.seq = append(c.seq, sm[1])
		}
		c.tail = m.Content[max(0, len(m.Content)-300):]
	}
	return c
}

func checkSentinels(s *scenario, seq []string) {
	want := expectedSentinels()
	missing, dup := 0, 0
	count := map[string]int{}
	for _, x := range seq {
		count[x]++
	}
	for _, w := range want {
		switch count[w] {
		case 0:
			missing++
		case 1:
		default:
			dup++
		}
	}
	ordered := len(seq) == len(want)
	for i := range seq {
		if !ordered || seq[i] != want[i] {
			ordered = false
			break
		}
	}
	s.Check("R-1 nothing lost: every row and paragraph present", missing == 0, "0 missing of "+fmt.Sprint(len(want)), fmt.Sprint(missing))
	s.Check("R-2 nothing duplicated across parts", dup == 0, "0 duplicated", fmt.Sprint(dup))
	s.Check("R-6 de-chunked content is in the original order", ordered, "same order as the final", fmt.Sprintf("%d sentinels seen, in order=%v", len(seq), ordered))
}

const proseParas = 220

// longAnswer is a markdown final: a 200-row table, then ~100 KB of prose in
// numbered paragraphs.
func longAnswer(tok string) string {
	var b strings.Builder
	b.WriteString("Report for " + tok + "\n\n| HeaderAlpha | HeaderBeta | HeaderGamma |\n|---|---|---|\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "| ROW%03d-%s | value %d | %s |\n", i, tok, i*7, strings.Repeat("x", 40))
	}
	b.WriteString("\n")
	filler := strings.Repeat("Lorem ipsum dolor sit amet, consectetur adipiscing elit. ", 8)
	for i := 0; i < proseParas; i++ {
		fmt.Fprintf(&b, "PROSE%04d-%s %s\n\n", i, tok, filler)
	}
	return b.String()
}

func expectedSentinels() []string {
	var out []string
	for i := 0; i < 200; i++ {
		out = append(out, fmt.Sprintf("ROW%03d", i))
	}
	for i := 0; i < proseParas; i++ {
		out = append(out, fmt.Sprintf("PROSE%04d", i))
	}
	return out
}
