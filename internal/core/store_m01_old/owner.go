package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const OwnerStaleAfter = 90 * time.Second
const DisabledFile = "DISABLED"

type Ident struct {
	Host        string
	InstallHost string
	PID         int
	BootID      string
}

type Owner struct {
	Generation  int64
	Host        string
	InstallHost string
	PID         int
	BootID      string
	HeartbeatAt int64
}

const ownerSQL = `SELECT generation,host,install_host,pid,boot_id,COALESCE(heartbeat_at,0) FROM owner WHERE id=1`

func scanOwner(sc scanner) (Owner, error) {
	var o Owner
	err := sc.Scan(&o.Generation, &o.Host, &o.InstallHost, &o.PID, &o.BootID, &o.HeartbeatAt)
	return o, err
}

func (s *Store) OwnerInfo() (Owner, bool, error) { return one(s.r.QueryRow(ownerSQL), scanOwner) }

func (s *Store) checkLease() error {
	if s.ls != nil {
		return s.ls.Check()
	}
	_, err := os.Stat(filepath.Join(filepath.Dir(s.path), DisabledFile))
	if err == nil {
		return ErrDisabled
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Store) Acquire(id Ident) (int64, error) {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.w == nil {
		return 0, ErrReadOnly
	}
	if id.InstallHost != "" && !strings.EqualFold(id.InstallHost, id.Host) {
		return 0, ErrWrongHost
	}
	if err := s.checkLease(); err != nil {
		return 0, err
	}
	deadGeneration, err := s.deadGeneration(id)
	if err != nil {
		return 0, err
	}
	var next int64
	err = s.write(func(t *Tx) error {
		current, _, err := one(t.row(ownerSQL), scanOwner)
		if err != nil {
			return err
		}
		if s.ls == nil && current.Generation != deadGeneration && current.HeartbeatAt != 0 && t.now-current.HeartbeatAt < OwnerStaleAfter.Milliseconds() {
			return fmt.Errorf("%w: %s pid %d", ErrOwnerLive, current.Host, current.PID)
		}
		next = current.Generation + 1
		_, err = t.exec(`INSERT INTO owner(id,generation,host,install_host,pid,boot_id,heartbeat_at)
VALUES(1,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET generation=excluded.generation,host=excluded.host,
 install_host=excluded.install_host,pid=excluded.pid,boot_id=excluded.boot_id,heartbeat_at=excluded.heartbeat_at`,
			next, id.Host, id.InstallHost, id.PID, id.BootID, t.now)
		return err
	})
	if err != nil {
		return 0, err
	}
	s.gen = next
	return next, nil
}

func (s *Store) deadGeneration(id Ident) (int64, error) {
	if s.ls != nil {
		return 0, nil
	}
	candidate, ok, err := s.OwnerInfo()
	if err != nil || !ok {
		return 0, err
	}
	if sameBoot(candidate, id) && (candidate.PID == id.PID || !s.pid(candidate.PID)) {
		return candidate.Generation, nil
	}
	return 0, nil
}

func sameBoot(o Owner, id Ident) bool {
	return strings.EqualFold(o.Host, id.Host) && o.BootID != "" && o.BootID == id.BootID
}

func (t *Tx) checkGeneration(expected int64) error {
	var g int64
	err := t.row(`SELECT generation FROM owner WHERE id=1 AND heartbeat_at IS NOT NULL`).Scan(&g)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && g != expected) {
		return ErrFenced
	}
	return err
}

func (s *Store) Heartbeat() error {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.gen == 0 {
		return ErrNotAcquired
	}
	if err := s.checkLease(); err != nil {
		return err
	}
	if s.ls != nil {
		return s.verifyGeneration()
	}
	return s.write(func(t *Tx) error {
		if err := t.checkGeneration(s.gen); err != nil {
			return err
		}
		_, err := t.exec(`UPDATE owner SET heartbeat_at=? WHERE id=1 AND heartbeat_at IS NOT ?`, t.now, t.now)
		return err
	})
}

// Fence must be checked outside a transaction before an external write.
func (s *Store) Fence() error {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.gen == 0 {
		return ErrNotAcquired
	}
	if s.ls != nil {
		if err := s.ls.Verify(); err != nil {
			return err
		}
		return s.verifyGeneration()
	}
	if err := s.checkLease(); err != nil {
		return err
	}
	return s.write(func(t *Tx) error {
		if err := t.checkGeneration(s.gen); err != nil {
			return err
		}
		_, err := t.exec(`UPDATE owner SET heartbeat_at=? WHERE id=1 AND (heartbeat_at<=? OR heartbeat_at>?)`,
			t.now, t.now-(OwnerStaleAfter/2).Milliseconds(), t.now)
		return err
	})
}

func (s *Store) verifyGeneration() error {
	return s.Read(func(t *Tx) error { return t.checkGeneration(s.gen) })
}

func (s *Store) Release() error {
	s.ownerMu.Lock()
	defer s.ownerMu.Unlock()
	if s.gen == 0 {
		return nil
	}
	if s.ls != nil {
		if err := s.ls.Verify(); err != nil {
			return err
		}
	}
	err := s.write(func(t *Tx) error {
		_, err := t.exec(`UPDATE owner SET heartbeat_at=NULL WHERE id=1 AND generation=? AND heartbeat_at IS NOT NULL`, s.gen)
		return err
	})
	if err == nil {
		s.gen = 0
	}
	return err
}
