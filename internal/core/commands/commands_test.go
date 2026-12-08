package commands_test

import (
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/core/catalog"
	"github.com/baaaaaaaka/pi-helper/internal/core/commands"
)

func TestPiGrammar(t *testing.T) {
	for _, tc := range []struct {
		text string
		want commands.Parsed
	}{
		{"PI: st", commands.Parsed{Form: commands.Command, Name: commands.Status, Prefix: commands.Pi}},
		{"pi-helper help more", commands.Parsed{Form: commands.Command, Name: commands.Help, Arg: "more", Prefix: commands.Helper}},
		{"thinking set High", commands.Parsed{Form: commands.Command, Name: commands.Effort, Arg: "set High"}},
		{"pi do something", commands.Parsed{Prefix: commands.Pi}},
		{"cx status", commands.Parsed{}},
		{"codex status", commands.Parsed{}},
		{"codex-helper status", commands.Parsed{}},
		{"helper goal pause", commands.Parsed{Form: commands.Command, Name: commands.Goal, Arg: "pause", Prefix: commands.Helper}},
	} {
		if got := commands.ParseWork(tc.text); got != tc.want {
			t.Errorf("ParseWork(%q) = %+v, want %+v", tc.text, got, tc.want)
		}
	}
	if got := commands.ParseControl("pi: upgrade NOW"); got.Name != commands.PiUpdate || got.Arg != "upgrade NOW" {
		t.Errorf("Pi update = %+v", got)
	}
	if got := commands.ParseControl("pi wd Some Folder"); got.Name != commands.Workspace || got.Arg != "Some Folder" {
		t.Errorf("Pi workspace = %+v", got)
	}
	if text, mentioned := commands.StripPiMention("@codex still works as plain text"); mentioned || text != "@codex still works as plain text" {
		t.Errorf("old mention parsed: %q, %v", text, mentioned)
	}
}

func TestHelpDocuments(t *testing.T) {
	c, err := catalog.New()
	if err != nil {
		t.Fatal(err)
	}
	control, err := commands.ControlHelp(c, " MORE ")
	if err != nil || !strings.Contains(control.Markdown, "`pi update now`") ||
		strings.Contains(control.Markdown, "skills migrate") {
		t.Fatalf("advanced Control help = %+v, %v", control, err)
	}
	work, err := commands.WorkHelp(c, "")
	if err != nil || !strings.HasPrefix(work.Markdown, "💬 Work chat\n") ||
		strings.Contains(work.Markdown, "`helper goal`") || strings.Contains(work.Markdown, "service tier") {
		t.Fatalf("short Work help = %+v, %v", work, err)
	}
}

func BenchmarkParseWork(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = commands.ParseWork("helper queue Review the notes")
	}
}
