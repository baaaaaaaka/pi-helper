package store

import "fmt"

type NotificationState string

const (
	NotificationQueued  NotificationState = "queued"
	NotificationSending NotificationState = "sending"
	NotificationSent    NotificationState = "sent"
	NotificationUnknown NotificationState = "unknown"
	NotificationDropped NotificationState = "dropped"
)

func notificationExits(s NotificationState) []NotificationState {
	switch s {
	case NotificationQueued:
		return []NotificationState{NotificationSending, NotificationDropped}
	case NotificationSending:
		return []NotificationState{NotificationSent, NotificationUnknown, NotificationQueued, NotificationDropped}
	case NotificationUnknown:
		return []NotificationState{NotificationSent, NotificationDropped}
	}
	return nil
}

type Notification struct {
	ID, BindingID, NextAttemptAt, CreatedAt int64
	Key, DependencyPrefix, Kind, Body, Note string
	State                                   NotificationState
}

const notificationColumns = `id,notification_key,binding_id,dependency_prefix,kind,body,state,next_attempt_at,created_at,note`
const dueNotificationsSQL = `SELECT ` + notificationColumns + ` FROM notifications WHERE state='queued'
 AND next_attempt_at<=? AND (next_attempt_at,id)>(?,?) ORDER BY next_attempt_at,id LIMIT ?`
const reconcileNotificationsSQL = `SELECT ` + notificationColumns + ` FROM notifications
 WHERE state IN ('sending','unknown') AND id>? ORDER BY id LIMIT ?`

func scanNotification(sc scanner) (Notification, error) {
	var n Notification
	err := sc.Scan(&n.ID, &n.Key, &n.BindingID, &n.DependencyPrefix, &n.Kind, &n.Body, &n.State, &n.NextAttemptAt, &n.CreatedAt, &n.Note)
	return n, err
}

func (t *Tx) AddNotification(v Notification) (int64, error) {
	return t.saveID(`INSERT INTO notifications(notification_key,binding_id,dependency_prefix,kind,body,state,next_attempt_at,created_at)
 VALUES(?,?,?,?,?,'queued',?,?) ON CONFLICT(notification_key) DO NOTHING RETURNING id`,
		`SELECT id FROM notifications WHERE notification_key=? AND binding_id=?`,
		[]any{v.Key, v.BindingID, v.DependencyPrefix, v.Kind, v.Body, v.NextAttemptAt, t.now}, []any{v.Key, v.BindingID})
}

func (t *Tx) DueNotifications(now int64, after DueCursor) ([]Notification, error) {
	rows, err := t.rows(dueNotificationsSQL, now, after.At, after.ID, maxPage)
	return list(scanNotification, rows, err)
}

func (t *Tx) ReconcileNotifications(after int64) ([]Notification, error) {
	rows, err := t.rows(reconcileNotificationsSQL, after, maxPage)
	return list(scanNotification, rows, err)
}

func (t *Tx) MoveNotification(id int64, to NotificationState, at int64, note string) error {
	if to == NotificationSending {
		if err := t.checkNotificationReady(id); err != nil {
			return err
		}
	}
	return move(t, "notifications", id, to, notificationExits, `state=?,next_attempt_at=?,note=?`, to, at, note)
}

func (t *Tx) checkNotificationReady(id int64) error {
	n, ok, err := one(t.row(`SELECT `+notificationColumns+` FROM notifications WHERE id=?`, id), scanNotification)
	if err != nil {
		return err
	}
	if !ok {
		return missing("notification", id)
	}
	if n.NextAttemptAt > t.now {
		return fmt.Errorf("%w: notification %d is not due", ErrState, id)
	}
	if n.DependencyPrefix == "" {
		return nil
	}
	ready, err := t.notificationDependency(n.BindingID, n.DependencyPrefix)
	if err != nil {
		return err
	}
	if !ready {
		return fmt.Errorf("%w: notification %d is waiting for confirmed delivery", ErrState, id)
	}
	return nil
}

func (t *Tx) notificationDependency(binding int64, prefix string) (bool, error) {
	return value[bool](t.row(`SELECT
 EXISTS(SELECT 1 FROM outbox WHERE delivery_key>=?1 AND delivery_key<?2 AND binding_id=?3 AND state='sent'
  AND ext_msg_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM outbox WHERE delivery_key>=?1 AND delivery_key<?2 AND binding_id=?3
  AND state IN ('queued','sending','unknown','dropped'))`, prefix, prefix+"\U0010FFFF", binding))
}
