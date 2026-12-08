// Package archtest enforces the dependency direction of ARCHITECTURE.md §3:
// core packages never import a concrete channel, provider or platform package.
package archtest

import (
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/baaaaaaaka/pi-helper/"

var forbidden = map[string][]string{
	"internal/core/": {"internal/channel/teams", "internal/provider", "internal/service", "internal/proxy", "internal/tui"},
}

func TestCoreDependencyDirection(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", "../...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasPrefix(fields[0], module) {
			continue
		}
		pkg := strings.TrimPrefix(fields[0], module)
		for prefix, bans := range forbidden {
			if !strings.HasPrefix(pkg, prefix) {
				continue
			}
			for _, imp := range fields[1:] {
				for _, ban := range bans {
					if strings.HasPrefix(imp, module+ban) {
						t.Errorf("%s imports %s", pkg, imp)
					}
				}
			}
		}
	}
}
