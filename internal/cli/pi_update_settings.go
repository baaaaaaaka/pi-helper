package cli

import (
	"encoding/json"

	"github.com/baaaaaaaka/pi-helper/internal/setup"
)

func configureManagedPiUpdate(agentDir string) error {
	return setup.EditPiSettings(agentDir, func(settings map[string]json.RawMessage) {
		const command = `["pih","--upgrade-pi","{version}"]`
		if _, userSetting := settings["selfUpdateCommand"]; !userSetting {
			settings["selfUpdateCommand"] = json.RawMessage(command)
		}
	})
}
