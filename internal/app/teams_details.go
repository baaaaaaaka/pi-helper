package app

import (
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

type TeamsDetails struct {
	Active, Parked, Queued, Running     int
	Unsent, Sending, Unconfirmed        int
	ControlID, ControlTitle, ControlURL string
	Version, Installed, Scheduled       string
}

// ReadTeamsDetails also serves offline CLI reads after the owner releases the store.
func ReadTeamsDetails(st *store.Store) (TeamsDetails, error) {
	var d TeamsDetails
	active, parked, err := st.WorkConversationCounts()
	if err != nil {
		return d, err
	}
	control, _, err := st.BoundControlConversation()
	if err != nil {
		return d, err
	}
	turns, err := st.OpenTurnCounts()
	if err != nil {
		return d, err
	}
	d.Active, d.Parked = active, parked
	d.ControlID, d.ControlTitle, d.ControlURL = control.ExtChatID, control.Title, control.ExtURL
	outbox, err := st.OutboxCounts()
	if err != nil {
		return d, err
	}
	versions, err := engine.ReadStoreStatus(st)
	if err != nil {
		return d, err
	}
	d.Queued, d.Running = turns[store.TurnQueued], turns[store.TurnStarting]+turns[store.TurnRunning]
	d.Unsent, d.Sending, d.Unconfirmed = outbox[store.OutQueued], outbox[store.OutSending], outbox[store.OutUnknown]
	d.Version, d.Installed, d.Scheduled = versions.RunningVersion, versions.UpdateInstalled, versions.UpdateScheduled
	return d, nil
}
