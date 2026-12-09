package lease

import (
	"errors"
	"os"
	"time"
)

// LinkClaim publishes a prepared file by hard link. If an NFS reply was lost,
// a link count of two on the unique source file proves the claim succeeded.
func LinkClaim(source, target string) (bool, error) {
	err := os.Link(source, target)
	if err == nil {
		return true, nil
	}
	if fi, serr := os.Stat(source); serr == nil {
		if n, known := linkCount(fi); known && n == 2 {
			return true, nil
		}
	}
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	return false, err
}

// ProcessGone reports whether this machine can confirm the recorded process
// has exited in the local kernel instance.
func ProcessGone(self, owner Ident, _ time.Time) bool {
	c := Config{Self: self}
	c.defaults()
	return c.dead(Record{
		Host: owner.Host, Boot: owner.Boot, PIDNS: owner.PIDNS,
		PID: owner.PID, Start: owner.Start,
	})
}
