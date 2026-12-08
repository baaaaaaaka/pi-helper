package store

type TaskState string

const (
	TaskQueued    TaskState = "queued"
	TaskRunning   TaskState = "running"
	TaskDone      TaskState = "done"
	TaskFailed    TaskState = "failed"
	TaskCancelled TaskState = "cancelled"
)

func taskExits(s TaskState) []TaskState {
	switch s {
	case TaskQueued:
		return []TaskState{TaskRunning, TaskCancelled}
	case TaskRunning:
		return []TaskState{TaskDone, TaskQueued, TaskFailed, TaskCancelled}
	}
	return nil
}

type Task struct {
	ID, NextAttemptAt, CreatedAt int64
	Key, Kind, Subject, Note     string
	State                        TaskState
}

const taskColumns = `id,task_key,kind,subject,state,next_attempt_at,created_at,note`
const dueTasksSQL = `SELECT ` + taskColumns + ` FROM tasks WHERE state='queued'
 AND next_attempt_at<=? AND (next_attempt_at,id)>(?,?) ORDER BY next_attempt_at,id LIMIT ?`
const runningTasksSQL = `SELECT ` + taskColumns + ` FROM tasks WHERE state='running' AND id>? ORDER BY id LIMIT ?`

func scanTask(sc scanner) (Task, error) {
	var v Task
	err := sc.Scan(&v.ID, &v.Key, &v.Kind, &v.Subject, &v.State, &v.NextAttemptAt, &v.CreatedAt, &v.Note)
	return v, err
}

func (t *Tx) AddTask(v Task) (int64, error) {
	return t.saveID(`INSERT INTO tasks(task_key,kind,subject,state,next_attempt_at,created_at)
 VALUES(?,?,?,'queued',?,?) ON CONFLICT(task_key) DO NOTHING RETURNING id`,
		`SELECT id FROM tasks WHERE task_key=? AND kind=? AND subject=?`,
		[]any{v.Key, v.Kind, v.Subject, v.NextAttemptAt, t.now}, []any{v.Key, v.Kind, v.Subject})
}

func (t *Tx) DueTasks(now int64, after DueCursor) ([]Task, error) {
	rows, err := t.rows(dueTasksSQL, now, after.At, after.ID, maxPage)
	return list(scanTask, rows, err)
}

func (t *Tx) RunningTasks(after int64) ([]Task, error) {
	rows, err := t.rows(runningTasksSQL, after, maxPage)
	return list(scanTask, rows, err)
}

func (t *Tx) MoveTask(id int64, to TaskState, at int64, note string) error {
	return move(t, "tasks", id, to, taskExits, `state=?,next_attempt_at=?,note=?`, to, at, note)
}

type Gate struct {
	Key, Reason string
	Until       int64
}

const activeGatesSQL = `SELECT key,until,reason FROM gates WHERE until>0 AND until>? AND (until,key)>(?,?)
 ORDER BY until,key LIMIT ?`

// SetGate extends a Retry-After deadline so a later response cannot shorten
// a throttle that already covers the same scope.
func (t *Tx) SetGate(key string, until int64, reason string) error {
	_, err := t.exec(`INSERT INTO gates(key,until,reason) VALUES (?,?,?)
 ON CONFLICT(key) DO UPDATE SET until=excluded.until,reason=excluded.reason WHERE excluded.until>gates.until`, key, until, reason)
	return err
}

func scanGate(sc scanner) (Gate, error) {
	var g Gate
	err := sc.Scan(&g.Key, &g.Until, &g.Reason)
	return g, err
}

func (t *Tx) Gate(key string) (Gate, bool, error) {
	return one(t.row(`SELECT key,until,reason FROM gates WHERE key=?`, key), scanGate)
}

func (t *Tx) Gates(now int64, after Gate) ([]Gate, error) {
	rows, err := t.rows(activeGatesSQL, now, after.Until, after.Key, maxPage)
	return list(scanGate, rows, err)
}
