package piagent

import "github.com/baaaaaaaka/pi-helper/internal/core/engine"

var (
	_ engine.Agent         = (*Adapter)(nil)
	_ engine.QuestionAgent = (*Adapter)(nil)
)
