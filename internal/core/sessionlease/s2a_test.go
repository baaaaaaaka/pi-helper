package sessionlease_test

import (
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"testing"
)

func TestS2AWriteLeaseWithMissingBootIdentityStaysBusy(t *testing.T) {
	root := t.TempDir()
	local := lease.Local("same-host", "known-boot")
	// Older launchers could leave a lease without boot or start evidence.
	incomplete := lease.Ident{Host: local.Host, PID: local.PID}
	stale := acquire(t, manager(t, root, incomplete, fixedClock), sessionID)
	t.Cleanup(func() { mustRelease(t, stale) })

	m := manager(t, root, local, fixedClock)
	snapshot := inspect(t, m, sessionID)
	if m.WriterGone(snapshot) {
		t.Fatal("process ownership was inferred without a boot identity")
	}
	busy(t, m, sessionID)
}
