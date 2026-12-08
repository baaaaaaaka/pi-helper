package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func TestPreviewLinesCacheKeyRefreshesLoadingPreview(t *testing.T) {
	state := newTestState(nil)
	state.loadingProjects = true
	state.loadingStartedAt = time.Now()
	key1 := previewLinesCacheKey(state, history.Project{}, nil, nil, false, Options{}, 40)
	state.loadingStartedAt = time.Now().Add(-500 * time.Millisecond)
	key2 := previewLinesCacheKey(state, history.Project{}, nil, nil, false, Options{}, 40)
	if key1 == key2 {
		t.Fatalf("loading preview cache key did not include loading tick")
	}
}

func TestBuildPreviewLinesShowsLoadingWhileProjectsLoading(t *testing.T) {
	state := newTestState(nil)
	state.loadingProjects = true
	state.loadingStartedAt = time.Now().Add(-1500 * time.Millisecond)

	lines := buildPreviewLines(history.Project{}, nil, nil, false, state, "", Options{})
	if len(lines) != 3 {
		t.Fatalf("unexpected loading preview lines: %#v", lines)
	}
	if !strings.Contains(lines[0], "Loading Pi session history...") {
		t.Fatalf("unexpected loading preview title: %q", lines[0])
	}
	if lines[1] != "Large histories can take a while." {
		t.Fatalf("unexpected loading preview hint: %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "Elapsed: ") {
		t.Fatalf("unexpected loading preview lines: %#v", lines)
	}
}

func TestBuildPreviewLinesPreservesSessionContentWhileProjectsLoadingWithExistingProjects(t *testing.T) {
	project := history.Project{
		Key:  "proj-1",
		Path: "/tmp/proj-1",
	}
	session := history.Session{
		SessionID: "sess-1",
		Summary:   "hello",
	}
	state := newTestState([]history.Project{project})
	state.loadingProjects = true
	state.loadingStartedAt = time.Now().Add(-1500 * time.Millisecond)

	lines := buildPreviewLines(project, &session, nil, false, state, "preview text", Options{})
	if len(lines) == 0 {
		t.Fatal("expected preview lines")
	}
	if strings.Contains(lines[0], "Loading Pi session history...") {
		t.Fatalf("expected existing session content, got %#v", lines)
	}
	foundSession := false
	for _, line := range lines {
		if line == "Session:" {
			foundSession = true
			break
		}
	}
	if !foundSession {
		t.Fatalf("expected session details, got %#v", lines)
	}
}

func TestIsPreviewNavKey(t *testing.T) {
	if !isPreviewNavKey(tcell.NewEventKey(tcell.KeyPgUp, 0, 0)) {
		t.Fatalf("expected KeyPgUp to be preview nav key")
	}
	if !isPreviewNavKey(tcell.NewEventKey(tcell.KeyEnd, 0, 0)) {
		t.Fatalf("expected KeyEnd to be preview nav key")
	}
	if !isPreviewNavKey(tcell.NewEventKey(tcell.KeyUp, 0, 0)) {
		t.Fatalf("expected KeyUp to be preview nav key")
	}
	if !isPreviewNavKey(tcell.NewEventKey(tcell.KeyDown, 0, 0)) {
		t.Fatalf("expected KeyDown to be preview nav key")
	}
	if isPreviewNavKey(tcell.NewEventKey(tcell.KeyRune, 'j', 0)) {
		t.Fatalf("expected rune j to be non-nav key")
	}
}

func TestApplyListNavigation(t *testing.T) {
	state := &listState{selected: 1}
	applyListNavigation(state, 0, 2, tcell.NewEventKey(tcell.KeyUp, 0, 0))
	if state.selected != 0 || state.scroll != 0 {
		t.Fatalf("expected reset on empty list")
	}

	cases := []struct {
		ev   *tcell.EventKey
		want int
	}{
		{tcell.NewEventKey(tcell.KeyUp, 0, 0), 0},
		{tcell.NewEventKey(tcell.KeyDown, 0, 0), 2},
		{tcell.NewEventKey(tcell.KeyPgUp, 0, 0), 0},
		{tcell.NewEventKey(tcell.KeyPgDn, 0, 0), 3},
		{tcell.NewEventKey(tcell.KeyHome, 0, 0), 0},
		{tcell.NewEventKey(tcell.KeyEnd, 0, 0), 4},
		{tcell.NewEventKey(tcell.KeyRune, 'k', 0), 0},
		{tcell.NewEventKey(tcell.KeyRune, 'j', 0), 2},
		{tcell.NewEventKey(tcell.KeyRune, 'g', 0), 0},
		{tcell.NewEventKey(tcell.KeyRune, 'G', 0), 4},
	}
	for _, tc := range cases {
		state = &listState{selected: 1}
		applyListNavigation(state, 5, 2, tc.ev)
		if state.selected != tc.want {
			t.Fatalf("expected selected %d, got %d", tc.want, state.selected)
		}
	}

	state = &listState{selected: 1}
	applyListNavigation(state, 5, 2, tcell.NewEventKey(tcell.KeyRune, 'x', 0))
	if state.selected != 1 {
		t.Fatalf("expected selection to remain unchanged")
	}
}

func TestApplyPreviewNavigation(t *testing.T) {
	state := &previewState{scroll: 5}
	applyPreviewNavigation(state, 0, 2, tcell.NewEventKey(tcell.KeyPgUp, 0, 0))
	if state.scroll != 0 {
		t.Fatalf("expected reset when no lines")
	}

	cases := []struct {
		ev   *tcell.EventKey
		want int
	}{
		{tcell.NewEventKey(tcell.KeyUp, 0, 0), 0},
		{tcell.NewEventKey(tcell.KeyDown, 0, 0), 2},
		{tcell.NewEventKey(tcell.KeyPgUp, 0, 0), 0},
		{tcell.NewEventKey(tcell.KeyPgDn, 0, 0), 3},
		{tcell.NewEventKey(tcell.KeyHome, 0, 0), 0},
		{tcell.NewEventKey(tcell.KeyEnd, 0, 0), 8},
	}
	for _, tc := range cases {
		state = &previewState{scroll: 1}
		applyPreviewNavigation(state, 10, 2, tc.ev)
		if state.scroll != tc.want {
			t.Fatalf("expected scroll %d, got %d", tc.want, state.scroll)
		}
	}
}

func TestEnsurePreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess.jsonl")
	longAnswer := strings.Repeat("long-answer-", 45) + "tail-marker"
	lines := []string{
		`{"timestamp":"2026-01-01T00:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"oldest prompt"}]}}`,
	}
	for i := 0; i < 24; i++ {
		lines = append(lines, `{"timestamp":"2026-01-01T00:00:01Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"middle update"}]}}`)
	}
	lines = append(lines, `{"timestamp":"2026-01-01T00:00:02Z","type":"event_msg","payload":{"type":"agent_message","phase":"final_answer","message":"`+longAnswer+`"}}`)
	if err := os.WriteFile(path, piFixture(lines...), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}

	screen := newTestScreen(t, 80, 24)
	state := newTestState(nil)
	session := &history.Session{FilePath: path}
	previewCh := make(chan previewEvent, 1)

	ensurePreview(screen, state, Options{}, session, nil, previewCh)
	cacheKey := previewCacheKey(session, nil)
	if _, ok := state.previewLoading[cacheKey]; !ok {
		t.Fatalf("expected preview loading to be set")
	}
	select {
	case ev := <-previewCh:
		if ev.cacheKey != cacheKey {
			t.Fatalf("expected cache key %q, got %q", cacheKey, ev.cacheKey)
		}
		if ev.err != nil {
			t.Fatalf("unexpected preview error: %v", ev.err)
		}
		if !strings.Contains(ev.text, "User:\noldest prompt") {
			t.Fatalf("preview did not include user prompt: %q", ev.text)
		}
		if !strings.Contains(ev.text, "Pi answer:\nmiddle update") {
			t.Fatalf("preview did not include visible Pi answer: %q", ev.text)
		}
		if !strings.Contains(ev.text, "tail-marker") {
			t.Fatalf("preview truncated long final answer: %q", ev.text)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for preview event")
	}

	state.previewCache[cacheKey] = previewCacheEntry{text: "cached"}
	ensurePreview(screen, state, Options{}, session, nil, previewCh)
	if _, ok := state.previewLoading[cacheKey]; !ok {
		t.Fatalf("expected preview loading to remain set")
	}
}

func TestEnsurePreviewDefaultShowsCompleteVisibleHistory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess.jsonl")
	var lines []string
	for i := 0; i < 30; i++ {
		lines = append(lines, `{"timestamp":"2026-01-01T00:00:01Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer `+strconv.Itoa(i)+`"}]}}`)
	}
	if err := os.WriteFile(path, piFixture(lines...), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}

	screen := newTestScreen(t, 80, 24)
	state := newTestState(nil)
	session := &history.Session{FilePath: path}
	previewCh := make(chan previewEvent, 1)

	ensurePreview(screen, state, Options{}, session, nil, previewCh)
	select {
	case ev := <-previewCh:
		if ev.err != nil {
			t.Fatalf("unexpected preview error: %v", ev.err)
		}
		if !strings.Contains(ev.text, "answer 0") {
			t.Fatalf("default preview should include complete visible history: %q", ev.text)
		}
		if !strings.Contains(ev.text, "answer "+strconv.Itoa(29)) {
			t.Fatalf("default preview missing newest answer: %q", ev.text)
		}
		if ev.meta.maxMessages != 0 {
			t.Fatalf("default max messages = %d, want complete history marker 0", ev.meta.maxMessages)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for preview event")
	}
}

func TestEnsurePreviewHonorsExplicitMessageLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess.jsonl")
	lines := []string{
		`{"timestamp":"2026-01-01T00:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"first prompt"}]}}`,
		`{"timestamp":"2026-01-01T00:00:01Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"last answer"}]}}`,
	}
	if err := os.WriteFile(path, piFixture(lines...), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}

	screen := newTestScreen(t, 80, 24)
	state := newTestState(nil)
	session := &history.Session{FilePath: path}
	previewCh := make(chan previewEvent, 1)

	ensurePreview(screen, state, Options{PreviewMessages: 1}, session, nil, previewCh)
	select {
	case ev := <-previewCh:
		if ev.err != nil {
			t.Fatalf("unexpected preview error: %v", ev.err)
		}
		if strings.Contains(ev.text, "first prompt") {
			t.Fatalf("preview ignored explicit message limit: %q", ev.text)
		}
		if !strings.Contains(ev.text, "last answer") {
			t.Fatalf("preview missing last answer: %q", ev.text)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for preview event")
	}
}

func TestEnsurePreviewInvalidatesCacheWhenSessionFileChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess.jsonl")
	writePreviewSession := func(text string) {
		line := `{"timestamp":"2026-01-01T00:00:00Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"` + text + `"}]}}`
		if err := os.WriteFile(path, piFixture(line), 0o644); err != nil {
			t.Fatalf("write session: %v", err)
		}
	}
	writePreviewSession("old answer")

	screen := newTestScreen(t, 80, 24)
	state := newTestState(nil)
	session := &history.Session{FilePath: path}
	previewCh := make(chan previewEvent, 2)
	cacheKey := previewCacheKey(session, nil)

	ensurePreview(screen, state, Options{}, session, nil, previewCh)
	first := <-previewCh
	applyPreviewEvent(state, first)
	if got := previewTextForItem(state, session, nil); !strings.Contains(got, "old answer") {
		t.Fatalf("expected old preview text, got %q", got)
	}

	writePreviewSession("new answer with changed size")
	ensurePreview(screen, state, Options{}, session, nil, previewCh)
	if got := previewTextForItem(state, session, nil); !strings.Contains(got, "old answer") || !strings.Contains(got, "Refreshing preview...") {
		t.Fatalf("expected stale preview to remain visible while refreshing, got %q", got)
	}
	if _, ok := state.previewCache[cacheKey]; !ok {
		t.Fatalf("stale preview cache should remain visible while refreshing")
	}
	second := <-previewCh
	applyPreviewEvent(state, second)
	if got := previewTextForItem(state, session, nil); !strings.Contains(got, "new answer with changed size") {
		t.Fatalf("expected refreshed preview text, got %q", got)
	}
}

func TestApplyPreviewEventIgnoresStaleResults(t *testing.T) {
	state := newTestState(nil)
	cacheKey := "session:one"
	oldMeta := previewCacheMeta{path: "/tmp/session.jsonl", size: 1, modTime: time.Unix(1, 0), filterVersion: previewFilterVersion}
	newMeta := previewCacheMeta{path: "/tmp/session.jsonl", size: 2, modTime: time.Unix(2, 0), filterVersion: previewFilterVersion}
	state.previewLoading[cacheKey] = newMeta

	applyPreviewEvent(state, previewEvent{cacheKey: cacheKey, meta: oldMeta, text: "stale"})
	if _, ok := state.previewCache[cacheKey]; ok {
		t.Fatalf("stale preview event should not populate cache")
	}
	if _, ok := state.previewLoading[cacheKey]; !ok {
		t.Fatalf("stale preview event should not clear current loading state")
	}

	applyPreviewEvent(state, previewEvent{cacheKey: cacheKey, meta: newMeta, text: "fresh"})
	if got := state.previewCache[cacheKey].text; got != "fresh" {
		t.Fatalf("cache text = %q, want fresh", got)
	}
	if _, ok := state.previewLoading[cacheKey]; ok {
		t.Fatalf("matching preview event should clear loading state")
	}
}

func TestApplyPreviewEventKeepsStalePreviewOnRefreshError(t *testing.T) {
	state := newTestState(nil)
	cacheKey := "session:one"
	oldMeta := previewCacheMeta{path: "/tmp/session.jsonl", size: 1, modTime: time.Unix(1, 0), filterVersion: previewFilterVersion}
	newMeta := previewCacheMeta{path: "/tmp/session.jsonl", size: 2, modTime: time.Unix(2, 0), filterVersion: previewFilterVersion}
	state.previewCache[cacheKey] = previewCacheEntry{text: "old preview", meta: oldMeta, revision: previewMetaRevision(oldMeta)}
	state.previewLoading[cacheKey] = newMeta
	session := &history.Session{SessionID: "one"}

	applyPreviewEvent(state, previewEvent{cacheKey: cacheKey, meta: newMeta, err: errors.New("read failed")})
	if got := state.previewCache[cacheKey].text; got != "old preview" {
		t.Fatalf("refresh error should keep stale preview, got %q", got)
	}
	if _, ok := state.previewLoading[cacheKey]; ok {
		t.Fatalf("refresh error should clear loading state")
	}
	got := previewTextForItem(state, session, nil)
	if !strings.Contains(got, "old preview") || !strings.Contains(got, "Preview refresh failed: read failed") {
		t.Fatalf("preview text should show stale preview plus refresh error, got %q", got)
	}
}

func TestEnsurePreviewSupersedesInFlightLoadWhenFileChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess.jsonl")
	line := `{"timestamp":"2026-01-01T00:00:00Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}}`
	if err := os.WriteFile(path, piFixture(line), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}
	screen := newTestScreen(t, 80, 24)
	state := newTestState(nil)
	session := &history.Session{SessionID: "sess-1", FilePath: path}
	cacheKey := previewCacheKey(session, nil)
	oldMeta := previewCacheMeta{path: path, size: 1, modTime: time.Unix(1, 0), filterVersion: previewFilterVersion}
	state.previewLoading[cacheKey] = oldMeta
	state.previewCache[cacheKey] = previewCacheEntry{text: "stale", meta: oldMeta}
	state.previewError[cacheKey] = previewErrorEntry{message: "stale error", meta: oldMeta}
	previewCh := make(chan previewEvent, 1)

	ensurePreview(screen, state, Options{}, session, nil, previewCh)
	currentMeta, err := previewCacheMetaFor(path, 0)
	currentMeta.headerID = session.SessionID
	if err != nil {
		t.Fatalf("stat session: %v", err)
	}
	if loadingMeta := state.previewLoading[cacheKey]; !loadingMeta.equal(currentMeta) {
		t.Fatalf("expected newer file revision to supersede old load, got %#v want %#v", loadingMeta, currentMeta)
	}
	if got := state.previewCache[cacheKey].text; got != "stale" {
		t.Fatalf("stale cache should remain visible while loading newer file revision, got %q", got)
	}
	if _, ok := state.previewError[cacheKey]; ok {
		t.Fatalf("stale error should be removed while loading newer file revision")
	}
	select {
	case ev := <-previewCh:
		if !ev.meta.equal(currentMeta) {
			t.Fatalf("expected preview event for newer file revision, got %#v want %#v", ev.meta, currentMeta)
		}
		applyPreviewEvent(state, previewEvent{cacheKey: cacheKey, meta: oldMeta, text: "stale"})
		if got := state.previewCache[cacheKey].text; got != "stale" {
			t.Fatalf("stale in-flight event should not replace visible cache, got %q", got)
		}
		applyPreviewEvent(state, ev)
		if got := previewTextForItem(state, session, nil); !strings.Contains(got, "answer") {
			t.Fatalf("expected refreshed preview text, got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for superseding preview event")
	}
}

func TestEnsurePreviewCachesEmptyVisiblePreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess.jsonl")
	lines := []string{
		`{"timestamp":"2026-01-01T00:00:00Z","type":"response_item","payload":{"type":"function_call","name":"read","arguments":"{}"}}`,
		`{"timestamp":"2026-01-01T00:00:01Z","type":"response_item","payload":{"type":"function_call_output","output":"hidden tool output"}}`,
	}
	if err := os.WriteFile(path, piFixture(lines...), 0o644); err != nil {
		t.Fatalf("write session: %v", err)
	}
	screen := newTestScreen(t, 80, 24)
	state := newTestState(nil)
	session := &history.Session{SessionID: "sess-empty", FilePath: path}
	previewCh := make(chan previewEvent, 1)
	cacheKey := previewCacheKey(session, nil)

	ensurePreview(screen, state, Options{}, session, nil, previewCh)
	ev := <-previewCh
	applyPreviewEvent(state, ev)
	if got := previewTextForItem(state, session, nil); got != "" {
		t.Fatalf("empty visible preview should render empty text, got %q", got)
	}
	if _, ok := state.previewCache[cacheKey]; !ok {
		t.Fatalf("empty visible preview should still be cached")
	}
	ensurePreview(screen, state, Options{}, session, nil, previewCh)
	select {
	case ev := <-previewCh:
		t.Fatalf("empty cached preview should not reload: %#v", ev)
	default:
	}
}

func TestSelectSessionReturnsSelectionOnEnter(t *testing.T) {
	screen, initDone := newSelectSessionTestScreen(t)

	projectPath := t.TempDir()
	projects := []history.Project{{
		Key:  "proj-1",
		Path: projectPath,
		Sessions: []history.Session{{
			SessionID:   "sess-1",
			ProjectPath: projectPath,
			FilePath:    filepath.Join(projectPath, "sess-1.jsonl"),
		}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		<-initDone
		waitForScreenContains(t, screen, "sess-1")
		screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'l', 0))
		screen.PostEvent(tcell.NewEventKey(tcell.KeyDown, 0, 0))
		screen.PostEvent(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	}()

	selection, err := SelectSession(ctx, Options{Screen: screen,
		LoadProjects: func(context.Context) ([]history.Project, error) {
			return projects, nil
		},
	})
	if err != nil {
		t.Fatalf("SelectSession error: %v", err)
	}
	if selection == nil || selection.Session.SessionID != "sess-1" {
		t.Fatalf("unexpected selection: %#v", selection)
	}
}

func TestSelectSessionInitialLoadDoesNotBlockScreenInit(t *testing.T) {
	screen, initDone := newSelectSessionTestScreen(t)

	loadStarted := make(chan struct{})
	releaseLoad := make(chan struct{})
	done := make(chan error, 1)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	go func() {
		_, err := SelectSession(ctx, Options{Screen: screen,
			LoadProjects: func(context.Context) ([]history.Project, error) {
				close(loadStarted)
				<-releaseLoad
				return nil, nil
			},
		})
		done <- err
	}()

	waitForScreenInit(t, initDone)

	select {
	case <-loadStarted:
	case <-time.After(1 * time.Second):
		t.Fatal("timeout waiting for initial load to start")
	}

	waitForScreenContains(t, screen, "Loading Pi session history...")
	waitForScreenContains(t, screen, "Large histories can take a while.")

	close(releaseLoad)
	screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'q', 0))

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SelectSession error: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timeout waiting for SelectSession to exit")
	}
}

func TestSelectSessionInitialLoadPreservesProjectsOnPartialError(t *testing.T) {
	screen, initDone := newSelectSessionTestScreen(t)

	projectPath := t.TempDir()
	projects := []history.Project{{
		Key:  "proj-1",
		Path: projectPath,
		Sessions: []history.Session{{
			SessionID:   "sess-1",
			ProjectPath: projectPath,
			FilePath:    filepath.Join(projectPath, "sess-1.jsonl"),
		}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	go func() {
		<-initDone
		waitForScreenContains(t, screen, "sess-1")
		screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'l', 0))
		screen.PostEvent(tcell.NewEventKey(tcell.KeyDown, 0, 0))
		screen.PostEvent(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	}()

	selection, err := SelectSession(ctx, Options{Screen: screen,
		LoadProjects: func(context.Context) ([]history.Project, error) {
			return projects, errors.New("partial load failure")
		},
	})
	if err != nil {
		t.Fatalf("SelectSession error: %v", err)
	}
	if selection == nil || selection.Session.SessionID != "sess-1" {
		t.Fatalf("unexpected selection: %#v", selection)
	}
}

func TestSelectSessionCancelsInitialLoadOnQuit(t *testing.T) {
	screen, initDone := newSelectSessionTestScreen(t)

	loadStarted := make(chan struct{})
	loadCanceled := make(chan struct{})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	go func() {
		<-initDone
		<-loadStarted
		screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'q', 0))
	}()

	selection, err := SelectSession(ctx, Options{Screen: screen,
		LoadProjects: func(ctx context.Context) ([]history.Project, error) {
			close(loadStarted)
			<-ctx.Done()
			close(loadCanceled)
			return nil, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("SelectSession error: %v", err)
	}
	if selection != nil {
		t.Fatalf("expected nil selection, got %#v", selection)
	}

	select {
	case <-loadCanceled:
	case <-time.After(1 * time.Second):
		t.Fatal("timeout waiting for initial load to be canceled")
	}
}

func TestSelectSessionInitialLoadRecoversFromEventQueueFull(t *testing.T) {
	initDone := make(chan struct{})
	screen := &failLoadPostEventOnceScreen{
		sizedScreen:   &sizedScreen{Screen: tcell.NewSimulationScreen("UTF-8"), initDone: initDone, frames: make(chan struct{}, 1)},
		failLoadPosts: 1,
	}

	projectPath := t.TempDir()
	projects := []history.Project{{
		Key:  "proj-1",
		Path: projectPath,
		Sessions: []history.Session{{
			SessionID:   "sess-1",
			ProjectPath: projectPath,
			FilePath:    filepath.Join(projectPath, "sess-1.jsonl"),
		}},
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	go func() {
		<-initDone
		waitForScreenContains(t, screen, "sess-1")
		screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'l', 0))
		screen.PostEvent(tcell.NewEventKey(tcell.KeyDown, 0, 0))
		screen.PostEvent(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	}()

	selection, err := SelectSession(ctx, Options{Screen: screen,
		LoadProjects: func(context.Context) ([]history.Project, error) {
			return projects, nil
		},
	})
	if err != nil {
		t.Fatalf("SelectSession error: %v", err)
	}
	if selection == nil || selection.Session.SessionID != "sess-1" {
		t.Fatalf("unexpected selection: %#v", selection)
	}
}

func TestPostUIEventWithRetryReturnsOnContextCancelAfterEventQueueFull(t *testing.T) {
	screen := newTestScreen(t, 80, 24)
	fullScreen := &alwaysFullPostEventScreen{Screen: screen}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	returned := make(chan struct{})

	go func() {
		postUIEvent(ctx, done, fullScreen, &uiEvent{when: time.Now(), kind: "load"})
		close(returned)
	}()

	cancel()

	select {
	case <-returned:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timeout waiting for postUIEvent to return after context cancellation")
	}
}

func TestSelectSessionCancelsInitialLoad(t *testing.T) {
	screen, initDone := newSelectSessionTestScreen(t)

	loadReturned := make(chan error, 1)
	loadStarted := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	go func() {
		<-initDone
		<-loadStarted
		screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'q', 0))
	}()

	selection, err := SelectSession(ctx, Options{Screen: screen,
		LoadProjects: func(ctx context.Context) ([]history.Project, error) {
			close(loadStarted)
			<-ctx.Done()
			loadReturned <- ctx.Err()
			return nil, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("SelectSession error: %v", err)
	}
	if selection != nil {
		t.Fatalf("expected nil selection, got %#v", selection)
	}

	select {
	case err := <-loadReturned:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("LoadProjects error = %v, want context cancellation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for canceled initial load to return")
	}
}

func TestSelectSessionQuit(t *testing.T) {
	screen, initDone := newSelectSessionTestScreen(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	postEventsAfterInit(initDone, screen, tcell.NewEventKey(tcell.KeyRune, 'q', 0))

	selection, err := SelectSession(ctx, Options{Screen: screen,
		LoadProjects: func(context.Context) ([]history.Project, error) {
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("SelectSession error: %v", err)
	}
	if selection != nil {
		t.Fatalf("expected nil selection on quit")
	}
}
