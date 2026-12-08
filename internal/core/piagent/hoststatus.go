package piagent

import (
	"context"
	"errors"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

type HostStatus struct {
	Idle, Running, PendingInput, Question, Shell, Attached bool
	Token                                                  string
	LastUsed                                               int64
	RunSource                                              string
	Session                                                session.SessionID `json:"-"`
}

const hostStatusTimeout = 5 * time.Second

func HostIdentity(ctx context.Context, ep Endpoint) (session.SessionID, error) {
	ctx, cancel := context.WithTimeout(ctx, hostStatusTimeout)
	defer cancel()
	w, target, err := dial(ctx, ep)
	if err != nil {
		return session.SessionID{}, err
	}
	defer w.close()
	return target.session(), nil
}

func CheckHost(ctx context.Context, ep Endpoint) (HostStatus, error) {
	var status HostStatus
	ctx, cancel := context.WithTimeout(ctx, hostStatusTimeout)
	defer cancel()
	w, identity, err := dial(ctx, ep)
	if err != nil {
		return status, err
	}
	defer w.close()
	reply := struct {
		*HostStatus
		Target target
	}{HostStatus: &status}
	if err := w.call(request{Type: "idle_check"}, &reply, nil); err != nil {
		return status, err
	}
	if status.Idle != (status.Token != "") || status.LastUsed <= 0 {
		return status, errors.New("invalid Pi host activity")
	}
	status.Session = identity.session()
	if reply.Target != (target{}) {
		status.Session = reply.Target.session()
	}
	return status, nil
}

func StopHostIfIdle(ctx context.Context, ep Endpoint, token string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, hostStatusTimeout)
	defer cancel()
	w, _, err := dial(ctx, ep)
	if err != nil {
		return false, err
	}
	defer w.close()
	var out struct{ Status string }
	if err := w.call(request{Type: "save_and_stop", Token: token}, &out, nil); err != nil {
		return false, err
	}
	switch out.Status {
	case "stopping":
		return true, nil
	case "in_use":
		return false, nil
	default:
		return false, errors.New("Pi host did not confirm checkpoint")
	}
}
