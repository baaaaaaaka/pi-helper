package lease

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Timing are the lease's intervals. Production values are Scaled(90s).
//
//   - Beat: the owner rewrites its slot this often (its own goroutine).
//   - Valid: the owner acts for at most this long after the start of its
//     last successful renewal (or check) without renewing again.
//   - Poll: a standby reads the lease file this often.
//   - Stale: a standby takes over once the owner's slot has not changed
//     for this long by the standby's monotonic clock.
//   - Quiet: a successor of an owner that did not release waits this long
//     after writing its claim before it copies the store and serves.
//   - BatchDefer: a batch-job host waits this much longer than an
//     interactive standby before taking over from another host.
//
// Safety needs Quiet >= 1.5 * Valid: an owner whose last renewal read the
// file just before a claim was written acts for at most Valid after that
// renewal started (by its clock), and its successor starts Quiet after
// writing the claim (by its own clock), so the old owner has stopped first
// as long as the two clocks run at rates within a factor of 1.5. Clock
// offsets do not matter: no host compares its clock with another's.
// Liveness needs Stale far above Beat + Poll, so that a renewing owner is
// never judged stale (production: a change every 10 s, looked at every
// 20 s, judged after 90 s without one).
type Timing struct {
	Beat, Valid, Poll, Stale, Quiet, BatchDefer time.Duration
}

// ProductionStale is the production Stale bound.
const ProductionStale = 90 * time.Second

// Production is the production timing: beat 10s, valid 20s, poll 20s,
// stale 90s, quiet 30s, batch defer 60s.
func Production() Timing { return Scaled(ProductionStale) }

// Scaled derives every interval from the stale bound.
func Scaled(stale time.Duration) Timing {
	if stale <= 0 {
		stale = ProductionStale
	}
	return Timing{
		Beat:       stale / 9,
		Valid:      stale * 2 / 9,
		Poll:       stale * 2 / 9,
		Stale:      stale,
		Quiet:      stale / 3,
		BatchDefer: stale * 2 / 3,
	}
}

// Config is an Acquire request.
type Config struct {
	// Anchor is the store's base path (<dir>/core.sqlite). The lease files
	// live next to it.
	Anchor string
	Self   Ident
	Timing Timing
	// Wait makes a standby wait for the lease. Without it Acquire returns
	// ErrOwnerLive or ErrDisabled as soon as it sees a live owner or the
	// kill switch.
	Wait bool
	// Immediate claims only what can be claimed at the first look (no
	// owner, a released one, or a dead process of this machine) and
	// returns ErrOwnerLive otherwise: for a short command that writes the
	// store, never for a helper.
	Immediate bool
	// Report is told when the standby's reason for waiting changes.
	Report func(Standby)

	// Test hooks.
	Clock     func() time.Time
	Sleep     func(context.Context, time.Duration) error
	Alive     func(pid int) bool
	StartTime func(pid int) string
	BootTime  func() time.Time // when this machine booted (zero: unknown)
	// MountInfo returns /proc/self/mountinfo (nil: the mount is not
	// checked).
	MountInfo func() (string, error)
}

// Standby says why Acquire is waiting.
type Standby struct {
	Reason Reason
	Owner  Record // the slot being watched, if it decoded
	Gen    int64
	Err    error // ReasonError
}

// Reason is a standby state.
type Reason string

const (
	ReasonDisabled  Reason = "disabled"  // the kill-switch file exists
	ReasonLive      Reason = "live"      // the owner is renewing its lease
	ReasonWatching  Reason = "watching"  // not yet seen renewing; waiting for Stale
	ReasonBatch     Reason = "batch"     // eligible, deferring to interactive hosts
	ReasonError     Reason = "error"     // the lease file could not be read or claimed
	ReasonClaimLost Reason = "claimlost" // another standby won the claim
)

func (c *Config) defaults() {
	if c.Timing == (Timing{}) {
		c.Timing = Production()
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	if c.Sleep == nil {
		c.Sleep = sleepCtx
	}
	if c.Alive == nil {
		c.Alive = pidAlive
	}
	if c.StartTime == nil {
		c.StartTime = startTime
	}
	if c.BootTime == nil {
		c.BootTime = bootTime
	}
	if c.MountInfo == nil {
		c.MountInfo = mountInfo
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// dead reports whether r's process is known to be gone: a process of this
// machine whose pid is gone or now names another process, or a process of
// this host from before its last boot.
//
// A record with this host name and another boot id is from before this
// machine's last boot only if it was last renewed before that boot (this
// machine's clock wrote both times). A record renewed later comes from
// another machine with the same host name: nothing is known about its
// process, so it is waited out like any other host's.
func (c *Config) dead(r Record) bool {
	if c.Self.rebooted(r) {
		bt := c.BootTime()
		return !bt.IsZero() && r.Wall > 0 && r.Wall < bt.UnixMilli()
	}
	if !c.Self.sameMachine(r) {
		return false
	}
	if r.PID == c.Self.PID && r.Start == c.Self.Start {
		return false // this very process (cannot hold an unknown claim)
	}
	if !c.Alive(r.PID) {
		return true
	}
	if r.Start != "" {
		if st := c.StartTime(r.PID); st != "" && st != r.Start {
			return true
		}
	}
	return false
}

// observation tracks one slot's bytes by the local monotonic clock.
type observation struct {
	gen      int64
	raw      []byte
	since    time.Time // when these bytes were first seen
	valid    bool
	active   bool      // a change was seen: the owner renews
	eligible time.Time // when the slot first became eligible (batch defer)
}

type acquisition struct {
	cfg        Config
	p          paths
	obs        observation
	claimedTop int64 // a generation another standby won but has not written yet
	last       Standby
}

// Acquire waits for and claims the next generation of the lease. On
// success the returned Holder renews it from its own goroutine; the caller
// follows the Holder's Plan, then calls Activate and finally Release.
func Acquire(ctx context.Context, cfg Config) (*Holder, error) {
	cfg.defaults()
	a := acquisition{cfg: cfg, p: newPaths(cfg.Anchor)}
	poll := cfg.Timing.Poll
	if !cfg.Wait {
		// A foreground run decides quickly: it polls twice per beat until
		// the owner is seen renewing (refuse) or stale (take over).
		poll = max(cfg.Timing.Beat/2, time.Millisecond)
	}
	for first := true; ; first = false {
		if !first {
			if err := cfg.Sleep(ctx, poll); err != nil {
				return nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := a.attempt()
		if h != nil || err != nil {
			return h, err
		}
	}
}

func (a *acquisition) report(s Standby) {
	if a.cfg.Report != nil && (s.Reason != a.last.Reason || s.Gen != a.last.Gen) {
		a.cfg.Report(s)
	}
	a.last = s
}

func (a *acquisition) attempt() (*Holder, error) {
	if KillSwitch(a.p.dir) {
		if !a.cfg.Wait {
			return nil, ErrDisabled
		}
		a.report(Standby{Reason: ReasonDisabled})
		a.obs = observation{}
		return nil, nil
	}
	// A mount without close-to-open consistency could not see the
	// owner's renewals or a successor's claim: stay out of the lease.
	if err := checkMount(a.p.dir, a.cfg.MountInfo); err != nil {
		if !a.cfg.Wait {
			return nil, err
		}
		a.report(Standby{Reason: ReasonError, Err: err})
		a.obs = observation{}
		return nil, nil
	}
	v, err := readView(a.p.records)
	if err != nil {
		if !a.cfg.Wait {
			return nil, err
		}
		a.report(Standby{Reason: ReasonError, Err: err})
		return nil, nil
	}
	now := a.cfg.Clock()
	a.observe(v, now)
	g := a.obs.gen
	rec, recOK := v.record(g)
	why := a.eligible(rec, recOK, now)
	if a.cfg.Immediate && (why == "" || why == "stale") {
		return nil, fmt.Errorf("%w: %s", ErrOwnerLive, describe(rec, recOK, g))
	}
	if why == "" {
		return nil, a.waiting(rec, recOK)
	}
	return a.claim(v, rec, recOK, now, why)
}

func (a *acquisition) observe(v view, now time.Time) {
	g := v.head()
	if a.claimedTop > g {
		if s := v.raw(a.claimedTop); aborted(s) {
			a.claimedTop = 0
		} else {
			g = a.claimedTop
		}
	}
	raw := v.raw(g)
	if !a.obs.valid || g != a.obs.gen || !bytes.Equal(raw, a.obs.raw) {
		a.obs = observation{gen: g, raw: raw, since: now, valid: true, active: a.obs.active || a.obs.valid}
	}
}

func (a *acquisition) eligible(rec Record, recOK bool, now time.Time) string {
	switch {
	case a.obs.gen == 0:
		return "cold"
	case recOK && rec.State == Released:
		return "released"
	case recOK && a.cfg.dead(rec):
		return "dead"
	case now.Sub(a.obs.since) >= a.cfg.Timing.Stale:
		return "stale"
	default:
		return ""
	}
}

func (a *acquisition) waiting(rec Record, recOK bool) error {
	a.obs.eligible = time.Time{}
	g := a.obs.gen
	st := Standby{Reason: ReasonWatching, Gen: g, Owner: rec}
	if a.obs.active || (recOK && a.cfg.Self.sameMachine(rec)) {
		st.Reason = ReasonLive
		if !a.cfg.Wait {
			return fmt.Errorf("%w: %s", ErrOwnerLive, describe(rec, recOK, g))
		}
	}
	a.report(st)
	return nil
}

func (a *acquisition) claim(v view, rec Record, recOK bool, now time.Time, why string) (*Holder, error) {
	if a.obs.eligible.IsZero() {
		a.obs.eligible = now
	}
	// A batch host lets interactive standbys take over from another
	// host first; it never defers to a successor of its own host.
	g := a.obs.gen
	if a.cfg.Self.Batch && g != 0 && !(recOK && strings.EqualFold(rec.Host, a.cfg.Self.Host)) &&
		now.Sub(a.obs.eligible) < a.cfg.Timing.BatchDefer {
		if a.cfg.Immediate {
			return nil, fmt.Errorf("%w: %s", ErrOwnerLive, describe(rec, recOK, g))
		}
		a.report(Standby{Reason: ReasonBatch, Gen: g, Owner: rec})
		return nil, nil
	}
	gen := max(v.top, a.claimedTop) + 1
	h, err := tryClaim(&a.cfg, a.p, gen, a.obs, why)
	switch {
	case err != nil:
		if !a.cfg.Wait {
			return nil, err
		}
		a.report(Standby{Reason: ReasonError, Err: err, Gen: g})
	case h == nil:
		// Another standby won gen, or the watched slot changed.
		a.report(Standby{Reason: ReasonClaimLost, Gen: gen})
		a.claimedTop = gen
		a.obs = observation{}
	}
	return h, nil
}

func describe(r Record, ok bool, gen int64) string {
	if !ok {
		return fmt.Sprintf("generation %d", gen)
	}
	return fmt.Sprintf("%s pid %d (generation %d)", r.Host, r.PID, gen)
}

func newNonce() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// claimSlotUnchanged checks that the previous owner has not resumed renewing.
func claimSlotUnchanged(p paths, obs observation) (bool, error) {
	if obs.gen == 0 {
		return true, nil
	}
	cur, _, err := readOwn(p.records, obs.gen)
	if err != nil {
		return false, err
	}
	return bytes.Equal(cur, obs.raw) || (isEmpty(cur) && isEmpty(obs.raw)), nil
}

// tryClaim claims generation gen after obs's slot became eligible (why).
// It returns nil, nil when another process won gen or the watched slot
// changed meanwhile (its owner is alive after all).
func tryClaim(cfg *Config, p paths, gen int64, obs observation, why string) (*Holder, error) {
	nonce := newNonce()
	won, err := claim(p, gen, cfg.Self.Host+"-"+nonce)
	if err != nil || !won {
		return nil, err
	}
	rec := Record{
		Gen: gen, State: Claimed, Host: cfg.Self.Host, Boot: cfg.Self.Boot, PIDNS: cfg.Self.PIDNS,
		PID: cfg.Self.PID, Start: cfg.Self.Start, Batch: cfg.Self.Batch, Nonce: nonce,
		Wall: cfg.Clock().UnixMilli(), Why: why,
	}
	if r, ok, err := decode(obs.raw); ok && err == nil {
		rec.From = r.Host
	}
	abort := func() {
		rec.State = Aborted
		if data, err := encode(rec); err == nil {
			_ = writeSlot(p.records, gen, data)
		}
	}
	// The watched slot must still hold the bytes judged eligible: a
	// stale owner that resumed renewing keeps the store.
	same, err := claimSlotUnchanged(p, obs)
	if err != nil || !same {
		abort()
		return nil, err
	}
	start := cfg.Clock()
	data, err := encode(rec)
	if err != nil {
		return nil, err
	}
	if err := writeSlot(p.records, gen, data); err != nil {
		return nil, err
	}
	// Of two claimers that each write their slot and then read the slots
	// above it, at least one sees the other; the lower one backs off.
	own, later, err := readOwn(p.records, gen)
	if err != nil {
		abort()
		return nil, err
	}
	if later || !bytes.Equal(own, data) {
		abort()
		return nil, nil
	}
	v, err := readView(p.records)
	if err != nil {
		abort()
		return nil, err
	}
	h := newHolder(*cfg, p, rec, data, start)
	h.plan = plan(cfg, p, v, gen, why)
	h.rec.From = h.plan.From.Host
	h.start()
	return h, nil
}
