package app

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func RuntimeDir(home string) (string, error) {
	if base := os.Getenv("XDG_RUNTIME_DIR"); base != "" {
		return filepath.Abs(filepath.Join(base, "pih"))
	}
	if runtime.GOOS == "windows" {
		base, err := os.UserCacheDir()
		return filepath.Join(base, "pih", "run"), err
	}
	sum := sha256.Sum256([]byte(home))
	return filepath.Abs(filepath.Join(os.TempDir(), fmt.Sprintf("pih-%d-%x", os.Getuid(), sum[:6])))
}

func StateDir(home string) (string, error) {
	if override := strings.TrimSpace(os.Getenv("PIH_STATE_DIR")); override != "" {
		return filepath.Abs(expandHome(home, override))
	}
	if base := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); base != "" {
		return filepath.Abs(filepath.Join(expandHome(home, base), "pih"))
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		return filepath.Join(home, ".local", "state", "pih"), nil
	}
	base, err := os.UserConfigDir()
	return filepath.Join(base, "pih", "state"), err
}

func expandHome(home, value string) string {
	if suffix, ok := strings.CutPrefix(value, "~/"); ok {
		return filepath.Join(home, suffix)
	}
	return value
}
