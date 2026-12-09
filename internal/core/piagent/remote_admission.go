package piagent

import (
	"errors"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
)

const remoteSteerExpired = "remote Pi target run ended"

type RemoteAdmission struct {
	wire          *wire
	target        target
	key, expected string
	disposition   exchange.HostDisposition
	release       func()
}

func (p *RemoteAdmission) Close() {
	p.wire.close()
	p.release()
}

func (p *RemoteAdmission) note(ev event) {
	if p.disposition != "" || ev.Type != "input" || ev.Source != "teams" || ev.InputID != p.key ||
		(ev.Target != p.target && ev.Target != (target{})) {
		return
	}
	status := exchange.HostDisposition(ev.Status)
	switch status {
	case exchange.HostDelivered:
		if p.expected != "" && ev.RunID != p.expected {
			status = exchange.HostFailed
		}
		p.disposition = status
	case exchange.HostHandled, exchange.HostFailed, exchange.HostWrongTarget, exchange.HostSteerExpired:
		p.disposition = status
	}
}

func (p *RemoteAdmission) Wait() (exchange.HostDisposition, error) {
	for i := 0; i < maxWireEvents; i++ {
		if p.disposition != "" {
			return p.disposition, nil
		}
		ev, err := hostframe.Read[event](p.wire.conn)
		if err != nil {
			return "", err
		}
		p.note(ev)
	}
	return "", errors.New("remote Pi exceeded admission event limit")
}
