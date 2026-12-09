package setup

import (
	"errors"
	"os"
	"path/filepath"
)

// ImportPiCredential publishes a single credential after setup verifies it.
func ImportPiCredential(agentDir, stagedAuth, provider string) (err error) {
	staged, err := readPiSettings(stagedAuth)
	if err != nil {
		return err
	}
	value, found := staged[provider]
	if !found {
		return errors.New("Pi did not save an API key")
	}
	path := filepath.Join(agentDir, "auth.json")
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("Pi authentication link has no target")
	}
	// Pi serializes updates at the resolved auth.json path.
	lock := path + ".lock"
	if err := os.Mkdir(lock, 0o700); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(lock)) }()
	settings, err := readPiSettings(path)
	if err != nil {
		return err
	}
	settings[provider] = value
	return writePiSettings(path, settings, nil)
}
