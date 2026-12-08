package store

import (
	"fmt"
	"slices"
)

type MirrorState string

const (
	MirrorTracking MirrorState = "tracking"
	MirrorBaseline MirrorState = "baseline"
	MirrorIgnored  MirrorState = "ignored"
	MirrorMissing  MirrorState = "missing"
)

func mirrorExits(s MirrorState) []MirrorState {
	switch s {
	case MirrorTracking:
		return []MirrorState{MirrorBaseline, MirrorMissing, MirrorIgnored}
	case MirrorBaseline:
		return []MirrorState{MirrorTracking, MirrorMissing, MirrorIgnored}
	case MirrorMissing:
		return []MirrorState{MirrorTracking, MirrorBaseline, MirrorIgnored}
	case MirrorIgnored:
		return []MirrorState{MirrorTracking, MirrorBaseline}
	}
	return nil
}

type MirrorCursor struct {
	BindingID, SessionID, Offset, Line, Size, MTime int64
	EntryID, FileDevice, FileID                     string
	State                                           MirrorState
}

const mirrorColumns = `binding_id,session_id,byte_offset,line,entry_id,file_size,mtime,file_device,file_id,state`
const mirrorTrackingSQL = `SELECT ` + mirrorColumns + ` FROM mirror_cursors
WHERE binding_id=? AND session_id>? AND state IN ('tracking','baseline','missing') ORDER BY session_id LIMIT ?`

func scanMirror(sc scanner) (MirrorCursor, error) {
	var v MirrorCursor
	err := sc.Scan(&v.BindingID, &v.SessionID, &v.Offset, &v.Line, &v.EntryID, &v.Size, &v.MTime, &v.FileDevice, &v.FileID, &v.State)
	return v, err
}

func (t *Tx) Mirror(binding, session int64) (MirrorCursor, bool, error) {
	return one(t.row(`SELECT `+mirrorColumns+` FROM mirror_cursors WHERE binding_id=? AND session_id=?`, binding, session), scanMirror)
}

func (t *Tx) TrackedMirrors(binding, after int64) ([]MirrorCursor, error) {
	rows, err := t.rows(mirrorTrackingSQL, binding, after, maxPage)
	return list(scanMirror, rows, err)
}

// SaveMirror is used in the same transaction as Enqueue so a failed commit
// leaves the source at its previous durable position.
func (t *Tx) SaveMirror(v MirrorCursor) error {
	old, ok, err := t.Mirror(v.BindingID, v.SessionID)
	if err != nil {
		return err
	}
	if ok && old.State != v.State && !slices.Contains(mirrorExits(old.State), v.State) {
		return fmt.Errorf("%w: mirror %s to %s", ErrState, old.State, v.State)
	}
	if ok && old == v {
		return nil
	}
	_, err = t.exec(`INSERT INTO mirror_cursors(`+mirrorColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(binding_id,session_id) DO UPDATE SET byte_offset=excluded.byte_offset,line=excluded.line,
entry_id=excluded.entry_id,file_size=excluded.file_size,mtime=excluded.mtime,file_device=excluded.file_device,
file_id=excluded.file_id,state=excluded.state`,
		v.BindingID, v.SessionID, v.Offset, v.Line, v.EntryID, v.Size, v.MTime, v.FileDevice, v.FileID, v.State)
	return err
}
