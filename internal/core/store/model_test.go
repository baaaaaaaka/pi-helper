package store

import (
	"errors"
	"fmt"
	"math/rand"
	"testing"
)

type modelMessage struct {
	state   OutState
	due     int64
	attempt int64
	token   string
}

type deliveryModel struct {
	t      *testing.T
	s      *Store
	c      *clock
	random *rand.Rand
	rows   [12]modelMessage
}

func TestModelBasedDelivery(t *testing.T) {
	const steps = 192
	for _, seed := range []int64{1, 42, 518} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			s, c := openTest(t)
			binding := newWork(t, s, "model")
			m := deliveryModel{t: t, s: s, c: c, random: rand.New(rand.NewSource(seed))}
			var msgs []OutMsg
			for i := range m.rows {
				m.rows[i].state = OutQueued
				msgs = append(msgs, out(fmt.Sprint(i), OutFinal))
			}
			mustT(t, s.Update(func(tx *Tx) error { _, err := tx.Enqueue(binding, msgs); return err }))
			for i := 0; i < steps; i++ {
				m.step()
				m.compare()
			}
		})
	}
}

func (m *deliveryModel) ready() int64 {
	for _, r := range m.rows {
		if r.state == OutSending {
			return 0
		}
	}
	for i, r := range m.rows {
		if r.state == OutQueued {
			if r.due <= m.c.now().UnixMilli() {
				return int64(i) + 1
			}
			return 0
		}
	}
	return 0
}

var abortModel = errors.New("model rollback")

func (m *deliveryModel) step() {
	m.c.add(1_000_000)
	i := m.random.Intn(len(m.rows))
	id := int64(i) + 1
	action := m.random.Intn(6)
	if head := m.ready(); action == 0 && head != 0 {
		id, i = head, int(head)-1
	}
	next, legal := m.predict(id, action)
	revert := m.random.Intn(4) == 0
	err := m.s.Update(func(tx *Tx) error {
		if err := m.apply(tx, id, action, &next); err != nil {
			return err
		}
		if revert {
			return abortModel
		}
		return nil
	})
	switch {
	case !legal:
		wantErr(m.t, err, ErrState)
	case revert:
		wantErr(m.t, err, abortModel)
	default:
		mustT(m.t, err)
		m.rows[i] = next
	}
}

func (m *deliveryModel) predict(id int64, action int) (modelMessage, bool) {
	old := m.rows[id-1]
	next := old
	switch action {
	case 0:
		next.state, next.attempt = OutSending, old.attempt+1
		return next, id == m.ready()
	case 1:
		next.state = OutUnknown
		return next, old.state == OutSending
	case 2:
		next.state, next.due, next.token = OutQueued, m.c.now().UnixMilli()+5, ""
		return next, old.state == OutSending
	case 3:
		next.state, next.due = OutSent, 0
		return next, old.state == OutSending || old.state == OutUnknown
	case 4:
		next.state = OutDropped
		return next, old.state != OutSent && old.state != OutDropped
	default:
		next.state, next.due, next.token = OutQueued, m.c.now().UnixMilli()+5, ""
		return next, old.state == OutUnknown
	}
}

func (m *deliveryModel) apply(tx *Tx, id int64, action int, next *modelMessage) error {
	switch action {
	case 0:
		token, err := tx.BeginSend(id)
		next.token = token
		return err
	case 1:
		return tx.MarkUnknown(id, "lost")
	case 2:
		return tx.Requeue(id, next.due)
	case 3:
		return tx.MarkSent(id, "confirmed")
	case 4:
		return tx.Drop(id, "discarded")
	default:
		return tx.ResolveAbsent(id, m.rows[id-1].token, next.due)
	}
}

func (m *deliveryModel) compare() {
	mustT(m.t, m.s.Read(func(tx *Tx) error {
		heads, err := tx.NextSendable(tx.Now())
		mustT(m.t, err)
		var ready int64
		if len(heads) > 0 {
			ready = heads[0].ID
		}
		if ready != m.ready() || len(heads) > 1 {
			m.t.Fatalf("ready %+v, model %d", heads, m.ready())
		}
		for i, want := range m.rows {
			got, ok, err := tx.Outbox(int64(i) + 1)
			mustT(m.t, err)
			if !ok || got.State != want.state || got.NextAttemptAt != want.due || got.Attempt != want.attempt || got.AttemptToken != want.token {
				m.t.Fatalf("row %d = %+v, model %+v", i, got, want)
			}
		}
		return nil
	}))
}
