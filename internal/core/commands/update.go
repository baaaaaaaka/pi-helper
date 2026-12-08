package commands

import "strings"

// From cxp upgrade.go:508.
func parseUpdateArg(arg string) (prerelease, status, ok bool) {
	var toks []string
	for _, t := range strings.Fields(strings.ToLower(arg)) {
		if t != "update" && t != "upgrade" {
			toks = append(toks, t)
		}
	}
	if len(toks) == 0 {
		return false, false, false
	}
	for _, t := range toks {
		switch t {
		case "status":
			if len(toks) != 1 {
				return false, false, false
			}
			status = true
		case "now", "--now", "latest", "release", "stable":
		case "prerelease", "pre-release", "pre", "rc", "--pre", "--prerelease", "--include-prerelease":
			prerelease = true
		default:
			return false, false, false
		}
	}
	return prerelease, status, true
}
