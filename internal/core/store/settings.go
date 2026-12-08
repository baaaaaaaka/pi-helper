package store

import (
	"fmt"
	"slices"
)

type DashboardView struct {
	BindingID, UpdatedAt int64
	Key, ExternalID      string
	Digest               []byte
}

func (t *Tx) SaveDashboardView(v DashboardView) error {
	_, err := t.exec(`INSERT INTO dashboard_views(binding_id,view_key,external_id,digest,updated_at) VALUES(?,?,?,?,?)
 ON CONFLICT(binding_id,view_key) DO UPDATE SET external_id=excluded.external_id,digest=excluded.digest,
 updated_at=excluded.updated_at WHERE external_id<>excluded.external_id OR digest IS NOT excluded.digest`,
		v.BindingID, v.Key, v.ExternalID, v.Digest, t.now)
	return err
}

func (t *Tx) DashboardView(binding int64, key string) (DashboardView, bool, error) {
	return one(t.row(`SELECT binding_id,view_key,external_id,digest,updated_at FROM dashboard_views
 WHERE binding_id=? AND view_key=?`, binding, key), func(sc scanner) (DashboardView, error) {
		var v DashboardView
		err := sc.Scan(&v.BindingID, &v.Key, &v.ExternalID, &v.Digest, &v.UpdatedAt)
		return v, err
	})
}

func (t *Tx) RecordUnsupportedLevel(model, version, level string) error {
	_, err := t.exec(`INSERT INTO unsupported_levels(model,package_version,level,observed_at)
 VALUES(?,?,?,?) ON CONFLICT(model,package_version,level) DO NOTHING`, model, version, level, t.now)
	return err
}

func (t *Tx) UnsupportedLevel(model, version, level string) (bool, error) {
	return value[bool](t.row(`SELECT EXISTS(SELECT 1 FROM unsupported_levels
 WHERE model=? AND package_version=? AND level=?)`, model, version, level))
}

type Machine struct {
	ID, Label, Host string
	UpdatedAt       int64
}

func (t *Tx) SaveMachine(v Machine) error {
	_, err := t.exec(`INSERT INTO registry(machine_id,label,host,updated_at) VALUES(?,?,?,?)
 ON CONFLICT(machine_id) DO UPDATE SET label=excluded.label,host=excluded.host,updated_at=excluded.updated_at
 WHERE label<>excluded.label OR host<>excluded.host`, v.ID, v.Label, v.Host, t.now)
	return err
}

func (t *Tx) Machine(id string) (Machine, bool, error) {
	return one(t.row(`SELECT machine_id,label,host,updated_at FROM registry WHERE machine_id=?`, id),
		func(sc scanner) (Machine, error) {
			var v Machine
			err := sc.Scan(&v.ID, &v.Label, &v.Host, &v.UpdatedAt)
			return v, err
		})
}

type GoalState string

const (
	GoalUnset     GoalState = ""
	GoalActive    GoalState = "active"
	GoalPaused    GoalState = "paused"
	GoalCompleted GoalState = "completed"
	GoalCancelled GoalState = "cancelled"
)

func goalExits(s GoalState) []GoalState {
	switch s {
	case GoalUnset, GoalCompleted, GoalCancelled:
		return []GoalState{GoalActive}
	case GoalActive:
		return []GoalState{GoalPaused, GoalCompleted, GoalCancelled}
	case GoalPaused:
		return []GoalState{GoalActive, GoalCancelled}
	}
	return nil
}

type Goal struct {
	Text         string
	State        GoalState
	Budget, Used int64
}

func (t *Tx) Goal(thread int64) (Goal, bool, error) {
	return one(t.row(`SELECT COALESCE(goal_text,''),COALESCE(goal_status,''),
 COALESCE(goal_token_budget,0),COALESCE(goal_tokens_used,0) FROM threads WHERE id=?`, thread),
		func(sc scanner) (Goal, error) {
			var g Goal
			err := sc.Scan(&g.Text, &g.State, &g.Budget, &g.Used)
			return g, err
		})
}

// SaveGoal reserves typed persistence for R9. Goal commands are owned by the
// engine when that feature opens.
func (t *Tx) SaveGoal(thread int64, g Goal) error {
	if t.readOnly {
		return ErrReadOnly
	}
	old, ok, err := t.Goal(thread)
	if err != nil {
		return err
	}
	if !ok {
		return missing("thread", thread)
	}
	if old == g {
		return nil
	}
	if g.State == GoalUnset || (old.State != g.State && !slices.Contains(goalExits(old.State), g.State)) {
		return fmt.Errorf("%w: goal %s to %s", ErrState, old.State, g.State)
	}
	_, err = t.exec(`UPDATE threads SET goal_text=?,goal_status=?,goal_token_budget=?,goal_tokens_used=? WHERE id=?`,
		g.Text, g.State, g.Budget, g.Used, thread)
	return err
}
