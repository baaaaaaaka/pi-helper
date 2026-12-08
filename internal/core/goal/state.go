// Package goal defines native goal values shared by transport and presentation.
// Reserved for goal support (UX-DIFF R9).
package goal

// State is the native goal payload. Empty Status means confirmed absence only
// when returned by a successful query, or inside a known Snapshot.
type State struct {
	Objective       string `json:"objective"`
	Status          string `json:"status"`
	TokenBudget     *int64 `json:"tokenBudget,omitempty"`
	TokensUsed      int64  `json:"tokensUsed"`
	TimeUsedSeconds int64  `json:"timeUsedSeconds"`
	CreatedAt       int64  `json:"createdAt"`
	UpdatedAt       int64  `json:"updatedAt"`
}

// Snapshot distinguishes an unobserved/disconnected goal from known absence.
// Historical observations retain their value with Known=false.
type Snapshot struct {
	Known    bool // a successful native observation confirms the state (including absence)
	Observed bool // a native source exists; historical state is never substituted as current
	State
}
