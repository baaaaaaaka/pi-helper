package app

import (
	"context"
	"sync"

	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
)

const maxRemoteHandoffs = 128

type hostHandoffs struct {
	slots      chan struct{}
	unrecorded chan hostDisposition
	wg         sync.WaitGroup
}

type hostDisposition struct {
	id     string
	status exchange.HostDisposition
}

func newHostHandoffs() *hostHandoffs {
	return &hostHandoffs{
		slots:      make(chan struct{}, maxRemoteHandoffs),
		unrecorded: make(chan hostDisposition, maxRemoteHandoffs),
	}
}

func (h *hostHandoffs) take() bool {
	select {
	case h.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (h *hostHandoffs) give() { <-h.slots }

func (m hostInbox) watchAdmission(ctx context.Context, id string, admission *piagent.RemoteAdmission) {
	m.handoffs.wg.Go(func() {
		defer admission.Close()
		status, err := admission.Wait()
		if err != nil {
			m.handoffs.give()
			if ctx.Err() == nil {
				m.log.failure("Host mailbox admission observation")
			}
			return
		}
		m.recordAdmission(hostDisposition{id: id, status: status})
	})
}

func (m hostInbox) recordAdmission(receipt hostDisposition) {
	if err := m.mail.RecordHostDisposition(receipt.id, receipt.status); err != nil {
		m.log.failure("Host mailbox admission receipt")
		// The failed receipt retains one slot, so it always fits in the retry queue.
		m.handoffs.unrecorded <- receipt
		return
	}
	m.handoffs.give()
}

func (m hostInbox) retryAdmissions() {
	for range len(m.handoffs.unrecorded) {
		m.recordAdmission(<-m.handoffs.unrecorded)
	}
}
