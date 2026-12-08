package commands

import "testing"

// From cxp internal/core/engine/upgrade_test.go:358 (TestCodexTooOldMatches).
func TestParseUpdateArg(t *testing.T) {
	for arg, want := range map[string][3]bool{"now": {false, false, true}, "prerelease": {true, false, true}, "status": {false, true, true}, "": {}, "now please": {}} {
		p, s, ok := parseUpdateArg(arg)
		if [3]bool{p, s, ok} != want {
			t.Errorf("parseUpdateArg(%q) = %v %v %v", arg, p, s, ok)
		}
	}
}
