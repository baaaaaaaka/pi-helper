package engine

import (
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// A scan-only deadline is excluded from the read queues. It can still be
// moved earlier by the scan, an explicit read or the outage fallback.
func scanOnlyRead() time.Time { return time.Unix(1<<62, 0) }

// Graph may list new messages before it updates lastMessagePreview.
// Established streams keep cxp's direct safety reads even when scans succeed.
func (e *Engine) scanOnlyLocked(cs *convState, now time.Time) bool {
	return e.scanner != nil && e.scanBlind == 0 && cs.kind == store.KindWork &&
		cs.cursor == "" && !cs.autoParkOff && !e.polledLocked(cs, now)
}

func (e *Engine) readSweepInterval(chats int) time.Duration {
	const tokensPerChat = 2 // leave half the account rate for live reads
	return time.Duration(float64(chats) * tokensPerChat / e.cfg.ReadRate * float64(time.Second))
}

func (e *Engine) reportRead(message string) {
	if e.cfg.ReadDiagnostic != nil {
		e.cfg.ReadDiagnostic(message)
	}
}

func (e *Engine) noteAdmittedActivity(cs *convState) {
	e.mu.Lock()
	safety := safetyReadLocked(cs)
	e.mu.Unlock()
	e.heatUser(cs.id)
	if safety {
		e.reportRead("Teams direct safety read found pending input")
	}
}

func (e *Engine) requestDirectReadLocked(cs *convState, now time.Time) {
	if readStateLocked(cs) && cs.nextRead.Equal(scanOnlyRead()) {
		cs.nextRead = now
		e.indexReadLocked(cs)
		e.wakeReader()
	}
}

// An empty persisted stream has no older message to recover by modification
// time. Start its scan at the last confirmed empty window. Streams with
// history still get the direct startup pass to catch edits and deletions
// that the activity scan (ordered by creation time) cannot show.
func (e *Engine) deferEmptyStartupReads(open []store.Turn) error {
	if e.scanner == nil || e.tookOver != "" {
		return nil
	}
	pending, err := e.st.PendingOutboxConvs()
	if err != nil {
		return err
	}
	catchUp := make(map[int64]bool, len(open)+len(pending))
	for _, turn := range open {
		catchUp[turn.ConvID] = true
	}
	for _, conv := range pending {
		catchUp[conv] = true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	for _, cs := range e.convs {
		if catchUp[cs.id] || !emptyStartupRead(cs, now) || !e.scanOnlyLocked(cs, now) {
			continue
		}
		cs.nextRead = scanOnlyRead()
		if e.scanStart.IsZero() || cs.lastActivity.Before(e.scanStart) {
			e.scanStart = cs.lastActivity
		}
	}
	return nil
}

func emptyStartupRead(cs *convState, now time.Time) bool {
	return readStateLocked(cs) && cs.seeded && cs.cursor == "" &&
		!cs.nextRead.After(now) && !cs.lastActivity.IsZero()
}
