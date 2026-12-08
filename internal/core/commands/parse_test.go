package commands

import "testing"

// The chat command grammar follows v0.1.20 dashboard_commands.go
// (F-TRN-7, F-TRN-8, F-CTL-9).
func TestParseWork(t *testing.T) {
	for _, c := range []struct {
		text string
		form Form
		name Name
		arg  string
	}{
		// Prefixes and the trailing colon.
		{"helper status", Command, Status, ""},
		{"Helper: status", Command, Status, ""},
		{"!status", Command, Status, ""},
		{"/status", Command, Status, ""},
		{"pi status", Command, Status, ""},
		{"assistant close", Command, Close, ""},
		{"helper", Command, Help, ""},
		{"!", Command, Help, ""},
		// Short names: only after `/`, `!`, `pi`.
		{"!st", Command, Status, ""},
		{"/cl", Command, Close, ""},
		{"pi rt last", Command, Retry, "last"},
		{"!x all", Command, Cancel, "all"},
		{"!f out/report.md", Command, SendFile, "out/report.md"},
		{"!rn New Title", Command, Rename, "New Title"},
		{"!d", Command, Details, ""},
		{"!ph", Command, PublishHistory, ""},
		{"helper st", Text, "", ""},
		{"pi cl", Command, Close, ""},
		// Bare words.
		{"help", Command, Help, ""},
		{"help advanced", Command, Help, "advanced"},
		{"help me fix this", Text, "", ""},
		{"model", Command, Model, ""},
		{"models", Command, Model, "list"},
		{"efforts", Command, Effort, "list"},
		{"effort high", Command, Effort, "high"},
		{"default model x", Command, Default, "model x"},
		{"status", Text, "", ""},
		{"close", Text, "", ""},
		// Unknown names: `/`, `pi`, `helper` go to Pi; `!` does not.
		{"/compact", Text, "", ""},
		{"helper frobnicate", Text, "", ""},
		{"pi explain this", Text, "", ""},
		{"!frobnicate", Unknown, "frobnicate", ""},
		{"pi frobnicate", Text, "", ""},
		// Removed commands never reach Pi.
		{"helper restore-thread abc", Unknown, "restore-thread", "abc"},
		{"helper reload", Unknown, "reload", ""},
		{"!rs", Unknown, "rs", ""},
		{"/beacon", Unknown, "beacon", ""},
		{"beacon status", Unknown, "beacon", "status"},
		{"reload the page", Text, "", ""},
		// The core's own commands.
		{"helper unpause", Command, Unpause, ""},
		{"helper fork", Command, Fork, ""},
		{"", Text, "", ""},
		{"fix the bug", Text, "", ""},
	} {
		p := ParseWork(c.text)
		if p.Form != c.form || p.Name != c.name || p.Arg != c.arg {
			t.Errorf("ParseWork(%q) = %+v, want form %d name %q arg %q", c.text, p, c.form, c.name, c.arg)
		}
	}
}

func TestParseControl(t *testing.T) {
	for _, c := range []struct {
		text string
		form Form
		name Name
		arg  string
	}{
		{"3", Command, Select, "3"},
		{"0", Text, "", ""},
		{"+3", Text, "", ""},
		{"p", Command, Workspaces, ""},
		{"p 2", Command, Workspace, "2"},
		{"projects 2", Command, Workspaces, "2"},
		{"!p 2", Command, Publish, "2"},
		{"!w", Command, Workspace, ""},
		{"!wd x", Command, Workspace, "x"},
		{"st", Command, Status, ""},
		{"!st", Command, Status, ""},
		{"/status", Command, Status, ""},
		{"helper st", Command, Status, ""},
		{"helper status please", Text, "", ""},
		{"r s003", Command, Resume, "s003"},
		{"new /tmp/x", Command, New, "/tmp/x"},
		{"help advanced", Command, Help, "advanced"},
		{"helper help", Command, Help, ""},
		{"helper", Command, Help, ""},
		{"shutdown", Command, Shutdown, ""},
		{"!shutdown", Command, Shutdown, ""},
		{"/shutdown", Command, Shutdown, ""},
		{"helper shutdown", Command, Shutdown, ""},
		{"pi shutdown", Text, "", ""},
		{"pi update now", Command, PiUpdate, "update now"},
		{"pi update", Command, PiUpdate, "update"},
		{"pi update the docs", Text, "", ""},
		{"helper update now", Command, Update, "now"},
		{"helper update everything", Text, "", ""},
		{"helper restart now", Command, Restart, "now"},
		{"helper service restart now", Command, Restart, "now"},
		{"helper cancel all", Command, Cancel, "all"},
		{"helper cancel this please", Text, "", ""},
		{"/cancel", Command, Cancel, ""},
		// Work-only `helper …` commands: Wrong chat.
		{"helper close", Unknown, "close", ""},
		{"helper file out.txt", Unknown, "file", "out.txt"},
		{"helper retry last", Unknown, "retry", "last"},
		{"helper stats", Command, Stats, ""},
		{"helper stats now", Unknown, "stats", "now"},
		// Unknown and removed names.
		{"!frobnicate", Unknown, "frobnicate", ""},
		{"pi frobnicate", Text, "", ""},
		{"helper frobnicate", Text, "", ""},
		{"reload", Unknown, "reload", ""},
		{"restore-thread x", Unknown, "restore-thread", "x"},
		{"how do I start?", Text, "", ""},
	} {
		p := ParseControl(c.text)
		if p.Form != c.form || p.Name != c.name || p.Arg != c.arg {
			t.Errorf("ParseControl(%q) = %+v, want form %d name %q arg %q", c.text, p, c.form, c.name, c.arg)
		}
	}
}

func TestStripPiMention(t *testing.T) {
	for _, c := range []struct {
		in, out   string
		mentioned bool
	}{
		{"@pi fix it", "fix it", true},
		{"hey @Pi  !status", "hey !status", true},
		{"@pi", "", true},
		{"mail me at a@pi.io", "mail me at a@pi.io", false},
		{"no mention", "no mention", false},
	} {
		out, m := StripPiMention(c.in)
		if out != c.out || m != c.mentioned {
			t.Errorf("StripPiMention(%q) = %q, %v; want %q, %v", c.in, out, m, c.out, c.mentioned)
		}
	}
}
