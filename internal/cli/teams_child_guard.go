package cli

import (
	"fmt"
	"os"
	"strings"
)

func rejectTeamsChildManagement(action, advice string) error {
	switch value := strings.TrimSpace(os.Getenv("PIH_TEAMS_CHILD")); {
	case value == "1", strings.EqualFold(value, "true"), strings.EqualFold(value, "yes"):
		return fmt.Errorf("refusing to %s from a Pi turn launched by Teams helper; finish this turn first, then send `%s` in the Teams control chat", action, advice)
	default:
		return nil
	}
}
