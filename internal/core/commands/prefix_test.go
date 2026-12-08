package commands

import "testing"

func TestPiPrefixUsesControlShortNames(t *testing.T) {
	for _, tt := range []struct {
		text string
		want Parsed
	}{
		{"p", Parsed{Form: Command, Name: Workspaces}},
		{"p 1", Parsed{Form: Command, Name: Workspace, Arg: "1"}},
		{"pi p", Parsed{Form: Command, Name: Publish, Prefix: Pi}},
		{"PI: P Session-ID", Parsed{Form: Command, Name: Publish, Arg: "Session-ID", Prefix: Pi}},
		{"pi projects", Parsed{Form: Command, Name: Workspaces, Prefix: Pi}},
		{"pi wd /work", Parsed{Form: Command, Name: Workspace, Arg: "/work", Prefix: Pi}},
		{"pi frobnicate This", Parsed{Form: Text, Prefix: Pi}},
		{"pi shutdown", Parsed{Form: Text, Prefix: Pi}},
	} {
		if got := ParseControl(tt.text); got != tt.want {
			t.Errorf("ParseControl(%q) = %+v, want %+v", tt.text, got, tt.want)
		}
	}
}
