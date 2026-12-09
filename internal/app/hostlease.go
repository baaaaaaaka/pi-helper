package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
)

func (h *hostPool) terminalStartError(id session.SessionID, cause error) error {
	manager, err := sessionlease.New(h.cfg.SessionsDir(), h.self, h.cfg.Now)
	if err != nil {
		return errors.Join(cause, err)
	}
	for _, key := range [...]string{hostSessionKey(h.cfg.SessionsDir(), id), id.Path} {
		current, err := manager.Inspect(key)
		if err != nil {
			return errors.Join(cause, err)
		}
		if current.State == sessionlease.Held && !strings.EqualFold(current.Owner.Host, h.self.Host) {
			return fmt.Errorf("Pi session is open on %s. Use ssh %s to open its terminal", current.Owner.Host, current.Owner.Host)
		}
	}
	return cause
}

func (h *hostPool) WriterStopped(id session.SessionID) (bool, error) {
	manager, err := sessionlease.New(h.cfg.SessionsDir(), h.self, h.cfg.Now)
	if err != nil {
		return false, err
	}
	for _, key := range [...]string{hostSessionKey(h.cfg.SessionsDir(), id), id.Path} {
		current, err := manager.Inspect(key)
		if err != nil || !manager.WriterGone(current) {
			return false, err
		}
	}
	return true, nil
}

// Match the ID lease key in node/pih-control/src/session-lease.ts.
func hostSessionKey(root string, id session.SessionID) string {
	return sessionlease.SessionKey(root, id.Path, id.HeaderID)
}
