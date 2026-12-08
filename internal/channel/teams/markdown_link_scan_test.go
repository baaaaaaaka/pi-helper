package teams

import "testing"

func TestInlineLinkLookahead(t *testing.T) {
	for _, tc := range []struct{ md, html string }{
		{"[a\\]b](https://x.test/a_(b))", "<a href=\"https://x.test/a_(b)\">a]b</a> (https://x.test/a_(b))"},
		{"[x](lost [a](https://x.test)", "[x](lost <a href=\"https://x.test\">a</a> (https://x.test)"},
		{"![bad]( ) ![a](https://x.test)", "![bad]( ) Image: <a href=\"https://x.test\">a</a> (https://x.test)"},
		{"[outer [inner] [valid](https://x.test)", "[outer [inner] <a href=\"https://x.test\">valid</a> (https://x.test)"},
		{"x\xff y & < z > \" w '", "x\uFFFD y &amp; &lt; z &gt; &#34; w &#39;"},
	} {
		if got := inline(tc.md); got != tc.html {
			t.Errorf("inline(%q) = %q, want %q", tc.md, got, tc.html)
		}
	}
}
