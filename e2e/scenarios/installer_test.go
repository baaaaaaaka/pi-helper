package scenarios

import (
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

func TestInstallerEntryPoints(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "local", "INSTALL-ENTRYPOINTS", harness.Options{
		Guarantees: []string{"UX:B1", "UX:B8"},
		Title:      "the published shell and PowerShell installers use the pih release and Teams setup paths",
		NoStart:    true,
		Golden:     harness.GoldenOptions{Skip: "The installed distribution uses pih-specific entry points"},
	})
	for _, c := range [...]struct {
		file string
		want []string
	}{
		{"install.sh", []string{"pi-helper"}},
		{"install.ps1", []string{"pi-helper"}},
		{"scripts/teams-auth-bootstrap.sh", []string{"pih", "tenant", "client", "teams", "auth", "service", "help"}},
		{"scripts/teams-auth-bootstrap.ps1", []string{"pih", "tenant", "client", "teams", "auth", "service", "help"}},
	} {
		data, err := readDocument("../../" + c.file)
		if err != nil {
			t.Errorf("read %s: %v", c.file, err)
			continue
		}
		lower := strings.ToLower(data)
		for _, term := range c.want {
			s.Check(c.file+" uses "+term, strings.Contains(lower, term), term, c.file)
		}
	}
}
