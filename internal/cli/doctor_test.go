package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorLeavesMissingConfigUntouched(t *testing.T) {
	tmp := t.TempDir()
	config := filepath.Join(tmp, "config", "config.sqlite")
	entry := filepath.Join(tmp, "pi", "index.js")
	t.Setenv("PIH_PI_ENTRY", entry)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(tmp, "agent"))
	var out bytes.Buffer
	code := Execute(t.Context(), []string{"--config", config, "doctor"}, nil, &out, &out)
	if code != 1 || !strings.Contains(out.String(), "Proxy: not configured") || !strings.Contains(out.String(), entry) {
		t.Fatalf("exit %d, output %q", code, out.String())
	}
	for _, path := range []string{filepath.Dir(config), filepath.Dir(entry), filepath.Join(tmp, "agent")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("doctor changed %s: %v", path, err)
		}
	}
}
