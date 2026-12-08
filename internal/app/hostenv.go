package app

import (
	"errors"
	"path/filepath"
	"strconv"
)

func teamsPiChildEnv(parentPID int, entry string, executable func() (string, error)) ([]string, error) {
	// Keep the owning launcher's entry even if the file disappears during an update.
	var err error
	if entry == "" {
		entry, err = executable()
	}
	dir := ""
	if err == nil && filepath.IsAbs(entry) {
		dir = filepath.Dir(entry)
	} else {
		entry = ""
		if err == nil {
			err = errors.New("helper CLI entry must be absolute")
		}
	}
	return []string{
		"PIH_TEAMS_CHILD=1",
		"PIH_TEAMS_PARENT_PID=" + strconv.Itoa(parentPID),
		"PIH_CLI_PATH=" + entry,
		"PIH_CLI_DIR=" + dir,
	}, err
}
