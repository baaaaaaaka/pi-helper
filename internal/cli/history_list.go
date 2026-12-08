package cli

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/spf13/cobra"
)

func listHistory(cmd *cobra.Command, _ []string) error {
	agent, err := agentDir()
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	catalog, err := history.NewCatalog(history.Config{
		Root: filepath.Join(agent, "sessions"), CachePath: filepath.Join(cache, "pih", "history", "cache.sqlite"),
	})
	if err != nil {
		return err
	}
	projects, err := catalog.Refresh(cmd.Context())
	if err != nil {
		return err
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(projects)
}
