//go:build !windows

package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel/channeltest"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func TestShutdownRecordFailureResumesWork(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny creation")
	}
	synctest.Test(t, testShutdownRecordFailureResumesWork)
}

func testShutdownRecordFailureResumesWork(t *testing.T) {
	r := newVirtualRig(t)
	ctl := r.control()
	work := r.newWork(t.TempDir())
	dir := filepath.Dir(r.path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	r.ch.PostUser(ctl, "shutdown")
	r.wait("shutdown failure reply", func() bool { return len(r.own(ctl, "Shutdown failed")) == 1 })
	if _, exists, err := store.ReadStop(dir); err != nil || exists {
		t.Fatalf("failed shutdown published a stop: exists=%v err=%v", exists, err)
	}
	if r.e.stopping.Load() {
		t.Fatal("failed shutdown left the engine stopping")
	}
	r.e.mu.Lock()
	prefix := r.e.stopReply
	r.e.mu.Unlock()
	if prefix != "" {
		t.Fatalf("failed shutdown still protects reply %q", prefix)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r.ch.PostUser(work, "work after failed shutdown")
	r.wait("work resumes", func() bool { return len(r.own(work, "ANSWER to work after failed shutdown")) == 1 })
}

func TestFailedShutdownWakesPausedReads(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny creation")
	}
	dir := t.TempDir()
	st, err := store.OpenWith(filepath.Join(dir, "core.db"), store.Options{Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Acquire(store.Ident{Host: "h", PID: 1, BootID: "b"}); err != nil {
		t.Fatal(err)
	}
	defer st.Release()
	clk := &testClock{t: time.Unix(10_000, 0)}
	e, err := New(Config{Store: st, Channel: channeltest.New(), Agent: newAgent(), Now: clk.now})
	if err != nil {
		t.Fatal(err)
	}
	job := shutdownJob(t, st, clk.now())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Error(err)
		}
	}()

	// Model the receiver and scanner running after shutdown intent is set,
	// before the attempt to write DISABLED completes.
	e.stopping.Store(true)
	ctx := t.Context()
	if wait, ok := e.dispatchReads(ctx, nil); wait != 0 || !ok {
		t.Fatalf("receiver during shutdown: wait=%v ok=%v, want a paused timer", wait, ok)
	}
	if wait := e.scanTick(ctx, &activityScan{}); wait != 0 {
		t.Fatalf("scanner during shutdown: wait=%v, want a paused timer", wait)
	}
	e.cmdShutdown(ctx, job)
	for _, loop := range []struct {
		name string
		wake <-chan struct{}
	}{{"receiver", e.readWake}, {"scanner", e.scanWake}} {
		select {
		case <-loop.wake:
		default:
			t.Errorf("%s did not wake after the shutdown record failed", loop.name)
		}
	}
}

func shutdownJob(t *testing.T, st *store.Store, now time.Time) cmdJob {
	t.Helper()
	var job cmdJob
	const chat, key = "control", "shutdown"
	if err := st.Update(func(tx *store.Tx) error {
		var err error
		job.conv, err = tx.CreateConversation(store.NewConversation{Label: chat, Kind: store.KindControl, Channel: "teams", ExtChatID: chat})
		if err != nil {
			return err
		}
		msg := store.InboundMsg{ExtMsgID: key, ExtTime: ms(now), Sender: store.SenderOwner, Kind: store.InCommand, Body: key}
		admitted, err := tx.AdmitWindow(chat, job.conv, []store.InboundMsg{msg}, key)
		if err != nil {
			return err
		}
		if len(admitted) != 1 {
			return fmt.Errorf("admitted %d commands, want 1", len(admitted))
		}
		job.inbound = admitted[0].InboundID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return job
}
