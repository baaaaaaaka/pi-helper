package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/gofrs/flock"
	"github.com/spf13/cobra"
)

func (r *cliRuntime) loginAPIKey(cmd *cobra.Command, provider string) (err error) {
	if err := os.MkdirAll(r.agentDir, 0o700); err != nil {
		return err
	}
	lock, err := lockPiLogin(r.agentDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	if err := reclaimPiLoginStages(r.agentDir); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(r.agentDir, ".login-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(stage)) }()
	args := []string{"auth", "login", provider, "--api-key"}
	if err := r.runPiScript(cmd, r.cli, args, "PI_CODING_AGENT_DIR="+stage); err != nil {
		return err
	}
	auth := filepath.Join(stage, "auth.json")
	if err := r.piJSON(cmd.Context(), nil, "probe-key", provider, auth); err != nil {
		return err
	}
	return setup.ImportPiCredential(r.agentDir, auth, provider)
}

func lockPiLogin(dir string) (*flock.Flock, error) {
	lock := flock.New(filepath.Join(dir, ".pih-login.lock"))
	held, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !held {
		return nil, errors.New("another Pi API key login is in progress")
	}
	return lock, nil
}

const maxPiLoginEntries = 1024

func reclaimPiLoginStages(dir string) error {
	root, err := os.Open(dir)
	if err != nil {
		return err
	}
	entries, err := root.ReadDir(maxPiLoginEntries + 1)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if err := errors.Join(err, root.Close()); err != nil {
		return err
	}
	if len(entries) > maxPiLoginEntries {
		return fmt.Errorf("Pi agent directory exceeds %d entries", maxPiLoginEntries)
	}
	for _, entry := range entries {
		nonce, ok := strings.CutPrefix(entry.Name(), ".login-")
		if entry.IsDir() && ok && nonce != "" && strings.Trim(nonce, "0123456789") == "" {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
