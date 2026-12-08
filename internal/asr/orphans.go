package asr

import (
	"errors"
	"fmt"
	"os"
)

// A helper that dies without Close (SIGKILL, crash, power loss of a
// session) must not leave a 1-2 GB llama-server behind. Linux kills it with
// the helper (Pdeathsig), Windows through the kill-on-close job object; on
// every platform the server is also recorded under <cache>/run, and the next
// helper on the same host stops recorded servers whose helper is gone.
// Processes are identified by PID plus start time and executable, so a
// recycled PID is never killed.

type serverRecord struct {
	Host     string
	PID      int
	ID       string
	OwnerPID int
	OwnerID  string
}

func hostName() string {
	h, _ := os.Hostname()
	if h == "" {
		h = "localhost"
	}
	return h
}

// recordServer retains one connection for this server's lifetime. Platforms
// without process identities retain their existing parent-death protection.
func recordServer(root, host string, pid int) (*serverRegistration, error) {
	id, ok := processID(pid)
	owner, ownerOK := processID(os.Getpid())
	if !ok || !ownerOK {
		return nil, nil
	}
	db, err := openServerRecords(root)
	if err != nil {
		return nil, err
	}
	rec := serverRecord{Host: host, PID: pid, ID: id, OwnerPID: os.Getpid(), OwnerID: owner}
	if err = db.put(rec); err != nil {
		db.Close()
		return nil, err
	}
	return &serverRegistration{db: db, rec: rec}, nil
}

// reapOrphans reads only this host's records in bounded pages. No database
// transaction spans process inspection or termination.
func reapOrphans(root, host string) (err error) {
	if _, err := os.Stat(serverRecordsPath(root)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	db, err := openServerRecords(root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var after int
	const maxRecordPages = 32
	for range maxRecordPages {
		records, err := db.page(host, after)
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return nil
		}
		for _, rec := range records {
			after = rec.PID
			if id, ok := processID(rec.OwnerPID); ok && id == rec.OwnerID {
				continue
			}
			if err := killIfMatches(rec.PID, rec.ID); err != nil {
				return fmt.Errorf("stop orphaned server %d: %w", rec.PID, err)
			}
			if err = db.remove(rec); err != nil {
				return err
			}
		}
	}
	return errors.New("ASR server record scan reached its page limit")
}
