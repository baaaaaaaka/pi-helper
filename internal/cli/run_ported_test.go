package cli

import (
	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"os"
	"testing"
)

func TestSelectProfile(t *testing.T) {
	cfg := config.Config{
		Profiles: []config.Profile{
			{ID: "one", Name: "first"},
			{ID: "two", Name: "second"},
		},
	}

	if _, err := selectProfile(cfg, "one"); err != nil {
		t.Fatalf("expected profile by ID, got error %v", err)
	}
	if _, err := selectProfile(cfg, "second"); err != nil {
		t.Fatalf("expected profile by name, got error %v", err)
	}
	if _, err := selectProfile(cfg, "missing"); err == nil {
		t.Fatalf("expected missing profile error")
	}
	if _, err := selectProfile(cfg, ""); err == nil {
		t.Fatalf("expected error when multiple profiles exist without ref")
	}
}

func TestSelectProfileSingleDefault(t *testing.T) {
	cfg := config.Config{
		Profiles: []config.Profile{
			{ID: "only", Name: "only-profile"},
		},
	}
	p, err := selectProfile(cfg, "")
	if err != nil {
		t.Fatalf("expected single profile to be selected by default, got error %v", err)
	}
	if p.ID != "only" {
		t.Fatalf("expected profile ID %q, got %q", "only", p.ID)
	}
}

func TestIsTerminalFileRejectsCharacterDeviceThatIsNotTTY(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer f.Close()
	if isTerminalFile(f) {
		t.Fatalf("%s is a character device but should not be treated as a TTY", os.DevNull)
	}
}
