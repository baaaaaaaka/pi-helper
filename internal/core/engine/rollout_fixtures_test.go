package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"context"
	"slices"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

// Walk lists every rollout file (rollout-*.jsonl) under sessionsDir,
// oldest modification time first. Every directory is visited: a session
// started long ago may have been resumed recently.
func walkRolloutFixtures(sessionsDir string) ([]transcript.Found, error) {
	var out []transcript.Found
	err := filepath.WalkDir(sessionsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
			return nil
		}
		fi, err := transcript.Stat(path)
		if err != nil {
			return nil
		}
		out = append(out, transcript.Found{Path: path, Info: fi})
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Info.MTime.Before(out[j].Info.MTime) })
	return out, err
}

// ReadMeta reads the session_meta record (the first line) of a rollout.
func readRolloutFixtureMeta(path string) (transcript.SessionMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return transcript.SessionMeta{}, err
	}
	defer f.Close()
	lines, _, err := transcript.Read(f, 0, 1)
	if err != nil {
		return transcript.SessionMeta{}, err
	}
	if len(lines) == 0 || lines[0].Oversize {
		return transcript.SessionMeta{}, errors.New("transcript: no session_meta record")
	}
	ev := transcript.ParseLine(lines[0])
	if ev.Kind != transcript.KindSessionMeta {
		return transcript.SessionMeta{}, errors.New("transcript: first record is not session_meta")
	}
	return *ev.Meta, nil
}

// FirstPrompt returns the first user prompt of a rollout (for chat titles),
// reading at most limit bytes.
func firstRolloutFixturePrompt(path string, limit int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	lines, _, _ := transcript.Read(f, 0, limit)
	for _, l := range lines {
		if l.Oversize {
			continue
		}
		if ev := transcript.ParseLine(l); ev.Kind == transcript.KindUserMessage && !transcript.IsBoilerplate(ev.Text) {
			if text := transcript.StripHelperPrompt(ev.Text); text != "" {
				return text
			}
		}
	}
	return ""
}
func (e *Engine) startFirstWalk() {
	m := e.mirror
	found, err := walkRolloutFixtures(e.cfg.SessionsDir)
	if err != nil {
		e.logf("mirror walk: %v", err)
	}
	slices.Reverse(found)
	m.firstFound, m.firstPending = found, true
	m.firstAt = make(map[string]transcript.FileInfo, len(found))
	for _, f := range found {
		m.firstAt[f.Path] = f.Info
	}
}

// discoverFirst classifies the next batch of the start-up walk (reading a
// rollout's first record is what costs). When it is done, the
// older-directory cycle starts and a fresh store is marked as initialised.
func (e *Engine) discoverFirst(ctx context.Context) {
	m := e.mirror
	if !m.firstPending {
		return
	}
	n := min(firstWalkFiles, len(m.firstFound))
	n = e.considerFor(ctx, m.firstFound[:n:n], firstWalkClassify)
	m.firstFound = m.firstFound[n:]
	if ctx.Err() != nil || len(m.firstFound) > 0 {
		return
	}
	m.firstPending, m.firstFound, m.firstAt = false, nil, nil
	m.lastCycle = e.now()
	if m.first {
		if err := e.update(func(tx *store.Tx) error { return tx.SetMeta(metaMirrorInit, "1") }); err != nil {
			e.logf("mirror: %v", err)
		}
	}
}

// discoverOld walks the older day directories a few at a time: a session
// started long ago may have been resumed. One cycle over every directory
// starts at most every FullWalk. A tick stats about oldWalkFiles rollouts
// and considers what it listed for at most firstWalkClassify; the rest
// waits for the next tick, which lists nothing new until it is done. So a
// large sessions tree, walked whole with no age cut, never costs one long
// tick.
func (e *Engine) discoverOld(ctx context.Context) {
	m := e.mirror
	if m.firstPending {
		return // the start-up walk covers every directory
	}
	if len(m.oldFound) == 0 {
		now := e.now()
		if len(m.oldDirs) == 0 {
			if now.Sub(m.lastCycle) < e.t.FullWalk {
				return
			}
			m.lastCycle = now
			dirs, err := transcript.DayDirs(e.cfg.SessionsDir)
			if err != nil {
				e.logf("mirror walk: %v", err)
			}
			recent := now.Add(-48 * time.Hour)
			for _, d := range dirs {
				if d.Day.Before(recent.Truncate(24*time.Hour).AddDate(0, 0, -1)) {
					m.oldDirs = append(m.oldDirs, d.Path)
				}
			}
		}
		for len(m.oldDirs) > 0 && len(m.oldFound) < oldWalkFiles {
			dir := m.oldDirs[0]
			m.oldDirs = m.oldDirs[1:]
			f, err := walkRolloutFixtures(dir)
			if err != nil {
				e.logf("mirror walk: %v", err)
			}
			m.oldFound = append(m.oldFound, f...)
		}
	}
	n := e.considerFor(ctx, m.oldFound, firstWalkClassify)
	m.oldFound = m.oldFound[n:]
	if len(m.oldFound) == 0 {
		m.oldFound = nil
	}
}

// discover walks the recent day directories for rollouts not seen yet.
// discoverRecent walks the recent day directories (the last 48 h, with a
// day of margin either side for time zones). A directory whose mtime did
// not change since its last walk is not listed again (B3): a new rollout
// changes it. Only its pending rollouts are stat'ed then; appends to
// tracked rollouts are mirrorPoll's.
func (e *Engine) discoverRecent(ctx context.Context, now time.Time) {
	m := e.mirror
	if m.recent == nil {
		m.recent = map[string]*recentDir{}
	}
	dirs := recentDayDirs(e.cfg.SessionsDir, now)
	var found []transcript.Found
	walked := map[string][]string{}
	for _, dir := range dirs {
		fi, err := os.Stat(dir)
		if err != nil {
			delete(m.recent, dir)
			continue
		}
		if rd := m.recent[dir]; rd != nil && rd.settled && fi.ModTime().Equal(rd.mtime) {
			for _, p := range rd.pending {
				if info, err := e.statFile(p); err == nil {
					found = append(found, transcript.Found{Path: p, Info: info})
				}
			}
			continue
		}
		f, err := walkRolloutFixtures(dir)
		if err != nil {
			e.logf("mirror walk: %v", err)
			delete(m.recent, dir)
		} else {
			m.recent[dir] = &recentDir{mtime: fi.ModTime(), settled: now.Sub(fi.ModTime()) >= dirSettle}
		}
		paths := make([]string, len(f))
		for i, x := range f {
			paths[i] = x.Path
		}
		walked[dir] = paths
		found = append(found, f...)
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Info.MTime.Before(found[j].Info.MTime) })
	e.consider(ctx, found)
	// What stays pending after this pass.
	keep := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		keep[dir] = true
		rd := m.recent[dir]
		if rd == nil {
			continue
		}
		paths, ok := walked[dir]
		if !ok {
			paths = rd.pending
		}
		rd.pending = e.mirrorPending(paths)
	}
	for dir := range m.recent {
		if !keep[dir] {
			delete(m.recent, dir)
		}
	}
}

// mirrorPending keeps the rollouts discovery must stat again (see
// recentDir.pending).
func (e *Engine) mirrorPending(paths []string) []string {
	var out []string
	e.mirror.mu.Lock()
	defer e.mirror.mu.Unlock()
	for _, p := range paths {
		if _, tracked := e.mirror.files[p]; tracked {
			continue
		}
		if state, known := e.mirror.known[p]; known && state != store.SrcBaseline {
			continue
		}
		out = append(out, p)
	}
	return out
}

// recentDayDirs are the sessions/YYYY/MM/DD directories the recent walk
// visits: from the day before now-48h to two days after now (UTC dates; a
// local date is within a day of them).
func recentDayDirs(sessionsDir string, now time.Time) []string {
	from := now.UTC().Add(-48*time.Hour).Truncate(24*time.Hour).AddDate(0, 0, -1)
	to := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 2)
	var out []string
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		out = append(out, filepath.Join(sessionsDir, d.Format("2006"), d.Format("01"), d.Format("02")))
	}
	return out
}

func (e *Engine) useRolloutFixtures() {
	e.readMeta = readRolloutFixtureMeta
	e.fixtureDiscovery = &sessionFixtureDiscovery{start: e.startFirstWalk, first: e.discoverFirst, old: e.discoverOld,
		find: func(ctx context.Context) { e.discoverRecent(ctx, e.now()) }, walk: walkRolloutFixtures, firstPrompt: firstRolloutFixturePrompt}
}
