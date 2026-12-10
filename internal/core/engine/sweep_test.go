package engine

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/channel/channeltest"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func sweepEngine(t *testing.T) (*Engine, *fakeAgent) {
	t.Helper()
	now := func() time.Time { return time.Unix(1_800_000_000, 0) }
	st, err := store.OpenWith(filepath.Join(t.TempDir(), "core.db"), store.Options{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Acquire(store.Ident{Host: "h", PID: 1, BootID: "b"}); err != nil {
		t.Fatal(err)
	}
	ag := newAgent()
	e, err := New(Config{Store: st, Channel: channeltest.New(), Agent: ag, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return e, ag
}

func sweepConversation(tx *store.Tx, label string) (int64, error) {
	return tx.CreateConversation(store.NewConversation{Label: label, Kind: store.KindWork,
		Channel: "teams", ExtChatID: label, ExtURL: "https://example.invalid/" + label})
}

func sweepTurn(tx *store.Tx, conv int64, key string) (store.Turn, error) {
	rows, err := tx.AdmitWindow("teams:chat:work", conv, []store.InboundMsg{
		{ExtMsgID: key, Sender: store.SenderOwner, Kind: store.InPrompt, Body: key},
	}, key)
	if err != nil {
		return store.Turn{}, err
	}
	if len(rows) != 1 || rows[0].TurnID == 0 {
		return store.Turn{}, errors.New("expected one turn")
	}
	tr, _, err := tx.Turn(rows[0].TurnID)
	return tr, err
}

func TestCancelBetweenStartingAndRegistration(t *testing.T) {
	t.Parallel()
	e, ag := sweepEngine(t)
	cs := &convState{kind: store.KindWork}
	var tr store.Turn
	if err := e.update(func(tx *store.Tx) (err error) {
		cs.id, err = sweepConversation(tx, "work")
		if err != nil {
			return err
		}
		tr, err = sweepTurn(tx, cs.id, "cancel-me")
		if err != nil {
			return err
		}
		return tx.MarkStarting(tr.ID, "pi")
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.update(func(tx *store.Tx) error {
		current, _, err := tx.Turn(tr.ID)
		if err != nil {
			return err
		}
		tr = current
		_, err = e.cancelModelHandoff(tx, cs, current)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	rs := &runState{turnID: tr.ID, done: make(chan struct{})}
	e.convs[cs.id], cs.running = cs, rs
	e.execTurn(context.Background(), cs, tr, TurnRequest{ConvID: cs.id, ThreadID: "pi"}, rs)
	if len(ag.runs) != 0 {
		t.Fatalf("cancelled input reached the backend: %+v", ag.runs)
	}
	if err := e.st.Read(func(tx *store.Tx) error {
		got, _, err := tx.Turn(tr.ID)
		if err == nil && got.State != store.TurnCancelled {
			t.Errorf("state = %q, want %s", got.State, store.TurnCancelled)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestForkCutoffSkipsDeliveredSteeringInput(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	var conv int64
	if err := e.update(func(tx *store.Tx) (err error) {
		conv, err = sweepConversation(tx, "work")
		if err != nil {
			return err
		}
		prior, err := sweepTurn(tx, conv, "finished")
		if err != nil {
			return err
		}
		if err := tx.MarkStarting(prior.ID, "pi"); err != nil {
			return err
		}
		if err := tx.MarkRunning(prior.ID, "finished-run"); err != nil {
			return err
		}
		if err := tx.FinishTurn(prior.ID, store.TurnCompleted, "", nil); err != nil {
			return err
		}
		supplement, err := sweepTurn(tx, conv, "supplement")
		if err != nil {
			return err
		}
		if err := tx.MarkSteering(supplement.ID, "pi", "current-run"); err != nil {
			return err
		}
		return tx.FinishTurn(supplement.ID, store.TurnCompleted, "", nil)
	}); err != nil {
		t.Fatal(err)
	}
	if got := e.lastCompletedCodexTurn(conv); got != "finished-run" {
		t.Fatalf("fork chose %q, want finished-run", got)
	}
}

func TestRejectedForkMarkerDoesNotReleaseParentLink(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	fake := e.cfg.Channel.(*channeltest.Fake)
	fake.SendFault = func(string, channel.Part) (bool, error) {
		return false, &channel.Rejected{Permanent: true, Err: errors.New("test rejection")}
	}
	var parent, child int64
	var row store.Outbox
	var token string
	if err := e.update(func(tx *store.Tx) (err error) {
		parent, err = sweepConversation(tx, "parent")
		if err != nil {
			return err
		}
		child, err = sweepConversation(tx, "child")
		if err != nil {
			return err
		}
		if err := tx.Bind(store.Thread{ConvID: child, ThreadID: "child", ForkParent: parent}); err != nil {
			return err
		}
		e.controlID, err = sweepConversation(tx, "control")
		if err != nil {
			return err
		}
		if err := e.enqueueNotice(tx, child, forkMarkBase(child), textForkHistoryDone); err != nil {
			return err
		}
		row, _, err = tx.Outbox(1)
		if err != nil {
			return err
		}
		token, err = tx.BeginSend(row.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.send(context.Background(), row, "child", token, nil)
	if err := e.st.Read(func(tx *store.Tx) error {
		marker, _, err := tx.Outbox(row.ID)
		if err != nil {
			return err
		}
		if marker.State != store.OutDropped {
			t.Errorf("marker state = %q", marker.State)
		}
		rows, err := tx.ActiveOutbox(parent)
		if len(rows) != 0 {
			t.Errorf("parent link was released: %+v", rows)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestForkSnapshotCopyFailureHasNoCompletion(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	e.cfg.FilesDir, e.cfg.SessionsDir = t.TempDir(), t.TempDir()
	if err := os.WriteFile(e.forkDir(), []byte("blocks snapshot directory"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(e.cfg.SessionsDir, "child.jsonl")
	body := `{"type":"session","version":3,"id":"child","cwd":"/work"}
{"type":"message","id":"one","parentId":null,"message":{"role":"user","content":"history"}}
`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	meta, err := transcript.ReadMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	prep := e.forkPreparePi(Forked{ThreadID: meta.ID, Path: path})
	if prep.err == nil || prep.child.Path != "" || prep.snapshot != "" {
		t.Fatalf("snapshot failure left a successful preparation: %+v", prep)
	}
}

func TestUnknownOutboxReloadsAfterReadFailure(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	if err := e.update(func(tx *store.Tx) error {
		conv, err := sweepConversation(tx, "work")
		if err != nil {
			return err
		}
		if _, err := tx.Enqueue(conv, []store.OutMsg{{DeliveryKey: "reply", Kind: store.OutFinal, Body: "reply"}}); err != nil {
			return err
		}
		if _, err := tx.BeginSend(1); err != nil {
			return err
		}
		return tx.MarkUnknown(1, "lost response")
	}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", e.st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("ALTER TABLE outbox RENAME TO inaccessible"); err != nil {
		t.Fatal(err)
	}
	next := e.resolvePass(t.Context())
	if _, err := db.Exec("ALTER TABLE inaccessible RENAME TO outbox"); err != nil {
		t.Fatal(err)
	}
	if next != e.t.Tick {
		t.Errorf("retry delay = %s, want %s", next, e.t.Tick)
	}
	e.resolvePass(t.Context())
	if e.unknown[1] == nil {
		t.Fatal("resolver skipped the restored unknown row")
	}
}

type liveSettingsAgent struct {
	*fakeAgent
	called bool
}

func (a *liveSettingsAgent) ApplyLiveSettings(_ context.Context, _, model, effort string) (bool, error) {
	a.called = model == "fake/quick" && effort == "low"
	return a.called, nil
}

func TestModelChangeReachesLivePiBeforeCommit(t *testing.T) {
	t.Parallel()
	e, fake := sweepEngine(t)
	a := &liveSettingsAgent{fakeAgent: fake}
	e.ag = a
	cs := &convState{kind: store.KindWork, running: &runState{}}
	threadID := base64.RawURLEncoding.EncodeToString([]byte(filepath.Join(t.TempDir(), "pi.jsonl") + "\x00session"))
	th := store.Thread{ThreadID: threadID, Model: "fake/probe", Effort: "medium"}
	var j cmdJob
	if err := e.update(func(tx *store.Tx) (err error) {
		cs.id, err = sweepConversation(tx, "work")
		if err != nil {
			return err
		}
		th.ConvID = cs.id
		if err := tx.Bind(th); err != nil {
			return err
		}
		rows, err := tx.AdmitWindow("teams:chat:work", cs.id, []store.InboundMsg{
			{ExtMsgID: "change", Sender: store.SenderOwner, Kind: store.InCommand, Body: "model use fake/quick low"},
		}, "cursor")
		if err != nil {
			return err
		}
		j = cmdJob{conv: cs.id, inbound: rows[0].InboundID}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.applyModelEffort(t.Context(), j, modelChat{cs: cs, th: th}, "fake/quick", "", "low", "", "switched")
	if !a.called {
		t.Fatal("running Pi never received model and thinking settings")
	}
}

func TestFullHostPoolPersistsQueueRetry(t *testing.T) {
	t.Parallel()
	e, _ := sweepEngine(t)
	cs := &convState{kind: store.KindWork}
	var tr store.Turn
	if err := e.update(func(tx *store.Tx) (err error) {
		cs.id, err = sweepConversation(tx, "work")
		if err != nil {
			return err
		}
		tr, err = sweepTurn(tx, cs.id, "waiting-for-a-slot")
		if err != nil {
			return err
		}
		if err := tx.MarkStarting(tr.ID, "pi"); err != nil {
			return err
		}
		tr, _, err = tx.Turn(tr.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.finish(t.Context(), cs, tr, TurnOutcome{HostCapacity: true, NotStarted: true, Status: StatusFailed}, false)
	if err := e.st.Read(func(tx *store.Tx) error {
		next, _, err := tx.Turn(tr.ID)
		if err != nil {
			return err
		}
		recovery, _, err := tx.Recovery(tr.ID)
		if next.State != store.TurnQueued || recovery.NextAttemptAt != ms(e.now().Add(e.t.CapacityBackoff)) {
			t.Errorf("queued turn = %+v, retry = %+v", next, recovery)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
