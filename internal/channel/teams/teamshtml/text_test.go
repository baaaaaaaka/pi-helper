package teamshtml

import (
	"strings"
	"testing"
)

func TestPlainTextFromTeamsHTML(t *testing.T) {
	for _, tt := range []struct{ input, text string }{
		{"  <P>one<BR />two</P><HR/><table><tr><TH>H</TH><td>X</td></tr></table>", "one\ntwo\n\n———\nH\tX"},
		{"<p>&lt;br&gt;&nbsp;literal  </p>", "<br>\u00a0literal"},
		{"\r\n  <p> first </p>\r\n <div>second</div>\n ", "first\n\nsecond"},
		{"  single line  ", "single line"},
	} {
		if got := PlainTextFromTeamsHTML(tt.input); got != tt.text {
			t.Errorf("input %q: got %q want %q", tt.input, got, tt.text)
		}
	}
}

func BenchmarkPlainTextFromTeamsHTML(b *testing.B) {
	input := "<p>" + strings.Repeat("context ", 512) + "</p>"
	b.ReportAllocs()
	for range b.N {
		PlainTextFromTeamsHTML(input)
	}
}
