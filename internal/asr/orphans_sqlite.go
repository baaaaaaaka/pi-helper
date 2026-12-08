package asr

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type serverRecordsDB struct{ *sql.DB }
type serverRegistration struct {
	db  *serverRecordsDB
	rec serverRecord
}

const serverPageSize = 128

func serverRecordsPath(root string) string {
	return filepath.Join(root, "run", "servers.sqlite")
}

func openServerRecords(root string) (*serverRecordsDB, error) {
	path := serverRecordsPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = f.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return connectServerRecords(path)
}

func connectServerRecords(path string) (*serverRecordsDB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(abs)
	u := url.URL{Scheme: "file", Path: slash}
	if len(slash) >= 2 && slash[1] == ':' {
		u.Path = "/" + slash
	}
	if strings.HasPrefix(slash, "//") {
		u.Host, u.Path, _ = strings.Cut(strings.TrimPrefix(slash, "//"), "/")
		u.Path = "/" + u.Path
	}
	u.RawQuery = url.Values{"mode": {"rw"}, "_pragma": {"busy_timeout(5000)"}}.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS servers (
		host TEXT NOT NULL, pid INTEGER NOT NULL CHECK(pid>0), identity TEXT NOT NULL CHECK(identity<>''),
		owner_pid INTEGER NOT NULL CHECK(owner_pid>0), owner_identity TEXT NOT NULL CHECK(owner_identity<>''),
		PRIMARY KEY(host,pid))`)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &serverRecordsDB{db}, nil
}

const serverRecordPut = `INSERT INTO servers(host,pid,identity,owner_pid,owner_identity) VALUES(?,?,?,?,?)
 ON CONFLICT(host,pid) DO UPDATE SET identity=excluded.identity,owner_pid=excluded.owner_pid,owner_identity=excluded.owner_identity
 WHERE (identity,owner_pid,owner_identity) IS NOT (excluded.identity,excluded.owner_pid,excluded.owner_identity)`

func (s *serverRecordsDB) put(r serverRecord) error {
	_, err := s.Exec(serverRecordPut, r.Host, r.PID, r.ID, r.OwnerPID, r.OwnerID)
	return err
}
func (s *serverRecordsDB) remove(r serverRecord) error {
	_, err := s.Exec(`DELETE FROM servers WHERE host=? AND pid=? AND identity=? AND owner_pid=? AND owner_identity=?`, r.Host, r.PID, r.ID, r.OwnerPID, r.OwnerID)
	return err
}
func (s *serverRecordsDB) page(host string, after int) ([]serverRecord, error) {
	rows, err := s.Query(`SELECT host,pid,identity,owner_pid,owner_identity FROM servers WHERE host=? AND pid>? ORDER BY pid LIMIT ?`, host, after, serverPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []serverRecord
	for rows.Next() {
		var r serverRecord
		if err = rows.Scan(&r.Host, &r.PID, &r.ID, &r.OwnerPID, &r.OwnerID); err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, rows.Err()
}
