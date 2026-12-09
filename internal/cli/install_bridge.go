package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/baaaaaaaka/pi-helper/internal/update/self"
)

func refreshInstalledBridge(target self.Runtime) error {
	bridge, err := installedBridgeDir()
	if err != nil || bridge == "" {
		return err
	}
	bundle := filepath.Join(filepath.Dir(target.Path), "node", "pih-bridge", "src", "index.ts")
	return self.PublishBridgeIndex(bridge, bundle)
}

func installedBridgeDir() (string, error) {
	exe := os.Getenv("PIH_STABLE_ENTRY")
	if exe == "" {
		var err error
		exe, err = os.Executable()
		if err != nil {
			return "", err
		}
	}
	roots := [...]string{filepath.Join(filepath.Dir(exe), ".pih-runtime"), installedRuntimeFromEnv()}
	for _, root := range roots {
		if root == "" {
			continue
		}
		path := filepath.Join(root, "pih-bridge")
		info, err := os.Lstat(filepath.Join(path, "package.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("invalid installed Pi bridge at %s", path)
		}
		return path, nil
	}
	return "", nil
}

func installedRuntimeFromEnv() string {
	control := os.Getenv("PIH_EGRESS_DIR")
	if !filepath.IsAbs(control) {
		return ""
	}
	root := filepath.Join(control, "..", "..", "..", "..")
	if filepath.Base(root) != ".pih-runtime" {
		return ""
	}
	return root
}
