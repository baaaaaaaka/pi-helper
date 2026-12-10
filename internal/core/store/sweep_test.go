package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStorePathsWithURICharacters(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		exclusive bool
	}{{"shared", false}, {"exclusive", true}} {
		t.Run(tc.name, func(t *testing.T) {
			name := "state#with%20escape"
			if runtime.GOOS != "windows" {
				name += "?query"
			}
			dir := filepath.Join(t.TempDir(), name)
			mustT(t, os.Mkdir(dir, 0o700))
			path := filepath.Join(dir, "core.sqlite")
			s, err := OpenWith(path, Options{Now: newClock().now, Exclusive: tc.exclusive})
			mustT(t, err)
			t.Cleanup(func() { s.Close() })
			_, err = s.Acquire(testIdent(100))
			mustT(t, err)
			_, err = os.Stat(path)
			mustT(t, err)
			newWork(t, s, "uri")
			rows, err := s.Conversations()
			mustT(t, err)
			if len(rows) != 1 || rows[0].Label != "uri" {
				t.Fatalf("conversations = %+v", rows)
			}
		})
	}
}

func TestParkRejectsTurnStartingAfterIdleCheck(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	conv := newWork(t, s, "work")
	mustT(t, s.Update(func(tx *Tx) error {
		rows, err := tx.AdmitWindow("teams:chat:work", conv, []InboundMsg{prompt("m", 1)}, "cursor")
		if err != nil {
			return err
		}
		return tx.MarkStarting(rows[0].TurnID, "th-work")
	}))
	err := s.Update(func(tx *Tx) error { return tx.Park(conv) })
	wantErr(t, err, ErrState)
}
