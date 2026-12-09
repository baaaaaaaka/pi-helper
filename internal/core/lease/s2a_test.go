package lease

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestS2ADamagedHeartbeatCannotReplaceNewestStore(t *testing.T) {
	e := newEnv(t)
	p := newPaths(e.anchor)
	e.put(rec(1, Released, ident("a", 1), "core.sqlite"))
	data := e.put(rec(2, Active, ident("b", 2), "core.g2.sqlite"))
	data[6] ^= 1
	if err := writeSlot(p.records, 2, data); err != nil {
		t.Fatal(err)
	}
	db := p.genDB(2)
	if err := os.WriteFile(db, []byte("latest committed state"), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := e.acquire(e.cfg(ident("c", 3), false))
	if h != nil || !errors.Is(err, ErrCorrupt) {
		t.Fatalf("unsafe takeover: holder=%v err=%v", h != nil, err)
	}
	if got, err := os.ReadFile(db); err != nil || string(got) != "latest committed state" {
		t.Fatalf("latest store = %q, %v", got, err)
	}
}

func TestS2ANewerBootOnOtherMachineCannotTakeActiveOwner(t *testing.T) {
	e := newEnv(t)
	owner := ident("duplicate", 1)
	r := rec(1, Active, owner, "core.sqlite")
	r.Wall = e.clock.Now().UnixMilli()
	e.put(r)
	candidate := ident("duplicate", 2)
	candidate.Boot = "different-machine-boot"
	e.boot = e.clock.Now().Add(time.Second)
	cfg := e.cfg(candidate, false)
	cfg.Immediate = true
	if h, err := e.acquire(cfg); h != nil || !errors.Is(err, ErrOwnerLive) {
		t.Fatalf("candidate acquired owner lease: holder=%v err=%v", h != nil, err)
	}
}
