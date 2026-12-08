package engine

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const (
	piColdStatBatch   = 16
	piInitialColdStat = 64
	piChangedPathsMax = 1024
	piKnownPathsMax   = 1 << 20
)

type piDiscovery struct {
	scan     *session.Discovery
	paths    []string
	known    map[string]struct{}
	pending  []transcript.Found
	deferred []string
	changed  map[string]struct{}
	cold     int
	done     bool
}

func (e *Engine) discoverPi(ctx context.Context) {
	m := e.mirror
	if m.piDiscovery == nil {
		scan, err := transcript.NewDiscovery(e.cfg.SessionsDir)
		if err != nil {
			e.logf("Pi session discovery: %v", err)
			return
		}
		m.piDiscovery = &piDiscovery{scan: scan, known: map[string]struct{}{}}
		m.firstPending = true
	}
	d := m.piDiscovery
	if len(d.pending) > 0 {
		d.pending = d.pending[e.considerFor(ctx, d.pending, firstWalkClassify):]
		return
	}
	paths, done, err := d.scan.Next(ctx, transcript.DiscoveryBatch)
	if err != nil {
		e.logf("Pi session discovery: %v", err)
	}
	total := len(d.paths)
	d.collectChanges(e)
	d.collectInitialPaths(e, paths)
	recheck := min(piInitialColdStat, len(d.deferred))
	for _, path := range d.deferred[:recheck] {
		d.collect(e, path)
	}
	clear(d.deferred[:recheck])
	d.deferred = d.deferred[recheck:]
	if len(d.deferred) == 0 {
		d.deferred = nil
		if !m.firstPending {
			d.collectCold(e, total)
		}
	}
	if m.firstPending {
		prioritizeRecentPiSessions(d.pending)
	}
	d.pending = d.pending[e.considerFor(ctx, d.pending, firstWalkClassify):]
	d.done = d.done || done
	if d.done && m.firstPending && len(d.pending) == 0 {
		e.finishPiDiscovery()
	}
}

func (d *piDiscovery) collectInitialPaths(e *Engine, paths []string) {
	olderThan := e.now().Add(-e.t.MirrorHotFor)
	m := e.mirror
	for _, path := range paths {
		if _, exists := d.known[path]; !exists && len(d.paths) < piKnownPathsMax {
			d.known[path] = struct{}{}
			d.paths = append(d.paths, path)
			if !d.done && m.watch.coversBaseline(path, olderThan, m) {
				d.deferred = append(d.deferred, path)
				continue
			}
		}
		d.collect(e, path)
	}
}

func (d *piDiscovery) collectCold(e *Engine, total int) {
	for range min(piColdStatBatch, total) {
		d.collect(e, d.paths[d.cold%total])
		d.cold = (d.cold + 1) % total
	}
}

func (d *piDiscovery) collectChanges(e *Engine) {
	left := piColdStatBatch
	for path := range d.changed {
		delete(d.changed, path)
		d.collect(e, path)
		left--
		if left == 0 {
			break
		}
	}
}

func (d *piDiscovery) checkSoon(path string) {
	if len(d.changed) >= piChangedPathsMax {
		return
	}
	if d.changed == nil {
		d.changed = make(map[string]struct{})
	}
	d.changed[path] = struct{}{}
}

// Match cxp's startup priority within each bounded scan batch.
func prioritizeRecentPiSessions(found []transcript.Found) {
	slices.SortFunc(found, func(a, b transcript.Found) int {
		if order := b.Info.MTime.Compare(a.Info.MTime); order != 0 {
			return order
		}
		return strings.Compare(a.Path, b.Path)
	})
}

func (e *Engine) closePiDiscovery() {
	if d := e.mirror.piDiscovery; d != nil {
		if err := d.scan.Close(); err != nil {
			e.logf("Pi session discovery close: %v", err)
		}
	}
}

func (d *piDiscovery) collect(e *Engine, path string) {
	e.mirror.mu.Lock()
	_, tracking := e.mirror.files[path]
	state := e.mirror.known[path]
	last, checked := e.mirror.checked[path]
	e.mirror.mu.Unlock()
	if tracking || (state != "" && state != store.SrcBaseline) {
		return
	}
	info, err := e.statFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			e.logf("Pi session stat: %v", err)
		}
		return
	}
	if checked && last.unchanged(info) {
		return
	}
	d.pending = append(d.pending, transcript.Found{Path: path, Info: info})
}

func (e *Engine) finishPiDiscovery() {
	m := e.mirror
	if m.first {
		if err := e.update(func(tx *store.Tx) error { return tx.SetMeta(metaMirrorInit, "1") }); err != nil {
			e.logf("mirror: %v", err)
			return
		}
		m.first = false
	}
	m.firstPending = false
}

func (e *Engine) sessionFiles() ([]transcript.Found, error) {
	if e.fixtureDiscovery != nil {
		return e.fixtureDiscovery.walk(e.cfg.SessionsDir)
	}
	return transcript.Walk(e.cfg.SessionsDir)
}

func (e *Engine) firstSessionPrompt(path string) string {
	if e.fixtureDiscovery != nil {
		return e.fixtureDiscovery.firstPrompt(path, firstPromptMax)
	}
	return transcript.FirstPrompt(path, firstPromptMax)
}

func displayThreadID(thread string) string {
	if id, ok := transcript.ParsePiThreadID(thread); ok {
		return id.HeaderID
	}
	return thread
}

// piThreadByHeader resolves a visible session ID only when the binding is unique.
func (e *Engine) piThreadByHeaderLocked(header string) string {
	var match string
	for _, c := range e.convs {
		if c.kind != store.KindWork || c.id == e.inboxID {
			continue
		}
		id, ok := transcript.ParsePiThreadID(c.threadID)
		if !ok || id.HeaderID != header || c.threadID == match {
			continue
		}
		if match != "" {
			return ""
		}
		match = c.threadID
	}
	return match
}

type sessionFixtureDiscovery struct {
	start            func()
	first, old, find func(context.Context)
	walk             func(string) ([]transcript.Found, error)
	firstPrompt      func(string, int64) string
}
