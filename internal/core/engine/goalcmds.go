package engine

import "github.com/baaaaaaaka/pi-helper/internal/core/catalog"

const cmdGoalName = "goal"

// Goal is reserved by UX-DIFF R9.
func (e *Engine) cmdGoal(j cmdJob) {
	e.reply(j, catalogText(catalog.Unavailable, "helper goal"), nil)
}
