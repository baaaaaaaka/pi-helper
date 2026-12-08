package piagent

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTitleValidation(t *testing.T) {
	for _, raw := range []string{`{}`, `{"title":""}`, `{"title":"a\nb"}`, `{"title":"x","extra":1}`, `{"title":"x"} {}`, `{"title":"` + strings.Repeat("中", 37) + `"}`, strings.Repeat("x", 8193)} {
		if v, err := ParseTitle(raw); err == nil {
			t.Errorf("accepted %q: %q", raw, v)
		}
	}
	if v, err := ParseTitle(`{"title":" 修复登录问题 "}`); err != nil || v != "修复登录问题" {
		t.Fatalf("%q %v", v, err)
	}
	prompt := TitlePrompt(strings.Repeat("中", 10000))
	var input string
	if err := json.Unmarshal([]byte(prompt[strings.LastIndex(prompt, "\n")+1:]), &input); err != nil || len(input) > 960 || !utf8.ValidString(input) {
		t.Fatalf("input bound: %d %v", len(input), err)
	}
}

func BenchmarkTitlePromptBounded(b *testing.B) {
	text := strings.Repeat("标题数据", 250000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = TitlePrompt(text)
	}
}
