package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func TestSelectSessionRefreshEvent(t *testing.T) {
	screen, initDone, events := newObservedSelectSessionTestScreen(t)

	var mu sync.Mutex
	calls := 0
	refreshCh := make(chan struct{})
	var once sync.Once

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := SelectSession(ctx, Options{Screen: screen,
			LoadProjects: func(context.Context) ([]history.Project, error) {
				mu.Lock()
				calls++
				if calls >= 2 {
					once.Do(func() { close(refreshCh) })
				}
				mu.Unlock()
				return nil, nil
			},
		})
		done <- err
	}()

	waitForScreenInit(t, initDone)
	if err := waitForSelectSessionUIEvent(ctx, events, "load"); err != nil {
		t.Fatal(err)
	}
	if err := screen.PostEvent(&uiEvent{kind: "refresh"}); err != nil {
		t.Fatal(err)
	}

	select {
	case <-refreshCh:
	case <-time.After(1 * time.Second):
		t.Fatalf("timeout waiting for refresh")
	}

	waitForScreenInit(t, initDone)
	screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'q', 0))

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SelectSession error: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("timeout waiting for SelectSession to exit")
	}

	mu.Lock()
	defer mu.Unlock()
	if calls < 2 {
		t.Fatalf("expected LoadProjects to refresh, got %d calls", calls)
	}
}

func TestSelectSessionAutoRefreshPreservesSelection(t *testing.T) {
	screen, initDone, observedEvents := newObservedSelectSessionTestScreen(t)

	projectPath1 := t.TempDir()
	projectPath2 := t.TempDir()
	base := time.Unix(1_700_000_000, 0)
	projects := []history.Project{
		{
			Key:  "proj-1",
			Path: projectPath1,
			Sessions: []history.Session{{
				SessionID:   "sess-1",
				ProjectPath: projectPath1,
				FilePath:    filepath.Join(projectPath1, "sess-1.jsonl"),
				ModifiedAt:  base.Add(2 * time.Minute),
			}},
		},
		{
			Key:  "proj-2",
			Path: projectPath2,
			Sessions: []history.Session{{
				SessionID:   "sess-2",
				ProjectPath: projectPath2,
				FilePath:    filepath.Join(projectPath2, "sess-2.jsonl"),
				ModifiedAt:  base.Add(time.Minute),
			}},
		},
	}
	refreshedProjects := []history.Project{
		projects[0],
		{
			Key:  "proj-2",
			Path: projectPath2,
			Sessions: []history.Session{
				{
					SessionID:   "sess-new",
					ProjectPath: projectPath2,
					FilePath:    filepath.Join(projectPath2, "sess-new.jsonl"),
					ModifiedAt:  base.Add(3 * time.Minute),
				},
				projects[1].Sessions[0],
			},
		},
	}

	refreshEnabled := make(chan struct{})
	refreshCh := make(chan struct{})
	var once sync.Once
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	driverErr := make(chan error, 1)
	go func() {
		<-initDone
		if err := waitForSelectSessionUIEvent(ctx, observedEvents, "load"); err != nil {
			driverErr <- fmt.Errorf("wait for initial load event: %w", err)
			cancel()
			return
		}
		for _, event := range []tcell.Event{
			tcell.NewEventKey(tcell.KeyRune, 'j', 0),
			tcell.NewEventKey(tcell.KeyRune, 'l', 0),
			tcell.NewEventKey(tcell.KeyDown, 0, 0),
		} {
			if err := screen.PostEvent(event); err != nil {
				driverErr <- fmt.Errorf("post navigation event: %w", err)
				cancel()
				return
			}
		}
		for _, key := range []struct {
			want        tcell.Key
			wantRune    rune
			description string
		}{
			{want: tcell.KeyRune, wantRune: 'j', description: "project navigation"},
			{want: tcell.KeyRune, wantRune: 'l', description: "session focus"},
			{want: tcell.KeyDown, description: "session selection"},
		} {
			if err := waitForSelectSessionKey(ctx, observedEvents, key.want, key.wantRune); err != nil {
				driverErr <- fmt.Errorf("wait for %s event: %w", key.description, err)
				cancel()
				return
			}
		}
		close(refreshEnabled)
		if err := screen.PostEvent(&uiEvent{when: time.Now(), kind: "refresh"}); err != nil {
			driverErr <- fmt.Errorf("post refresh event: %w", err)
			cancel()
			return
		}
		if err := waitForSelectSessionUIEvent(ctx, observedEvents, "refresh"); err != nil {
			driverErr <- fmt.Errorf("wait for refresh event: %w", err)
			cancel()
			return
		}
		select {
		case <-refreshCh:
		case <-ctx.Done():
			driverErr <- fmt.Errorf("wait for refreshed project data: %w", ctx.Err())
			cancel()
			return
		}
		if err := screen.PostEvent(tcell.NewEventKey(tcell.KeyEnter, 0, 0)); err != nil {
			driverErr <- fmt.Errorf("post enter event: %w", err)
			cancel()
			return
		}
		driverErr <- nil
	}()

	selection, err := SelectSession(ctx, Options{Screen: screen,
		LoadProjects: func(context.Context) ([]history.Project, error) {
			select {
			case <-refreshEnabled:
				once.Do(func() { close(refreshCh) })
				return refreshedProjects, nil
			default:
				return projects, nil
			}
		},
		// Drive the refresh event after the navigation events have been
		// observed. The ticker itself is covered by TestSelectSessionRefreshInterval;
		// making this event explicit keeps this identity-remapping test focused on
		// ordering rather than wall-clock scheduling.
		RefreshInterval: 0,
	})
	if driveErr := <-driverErr; driveErr != nil {
		t.Fatalf("drive SelectSession: %v", driveErr)
	}
	if err != nil {
		t.Fatalf("SelectSession error: %v", err)
	}
	if selection == nil || selection.Session.SessionID != "sess-2" {
		t.Fatalf("unexpected selection: %#v", selection)
	}
}

func TestSelectSessionAutoRefreshUpdatesThreadNameTitle(t *testing.T) {
	screen, initDone := newSelectSessionTestScreen(t)

	projectPath := t.TempDir()
	baseSession := history.Session{
		SessionID:   "sess-1",
		FirstPrompt: "original prompt",
		ProjectPath: projectPath,
		FilePath:    filepath.Join(projectPath, "sess-1.jsonl"),
		ModifiedAt:  time.Unix(1_700_000_000, 0),
	}
	initialProjects := []history.Project{{
		Key:      "proj-1",
		Path:     projectPath,
		Sessions: []history.Session{baseSession},
	}}
	renamedSession := baseSession
	renamedSession.ThreadName = "renamed thread"
	renamedProjects := []history.Project{{
		Key:      "proj-1",
		Path:     projectPath,
		Sessions: []history.Session{renamedSession},
	}}

	refreshEnabled := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	go func() {
		<-initDone
		waitForScreenContains(t, screen, "original prompt")
		close(refreshEnabled)
		screen.PostEvent(&uiEvent{kind: "refresh"})
		waitForScreenContains(t, screen, "renamed thread")
		screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, 'q', 0))
	}()

	selection, err := SelectSession(ctx, Options{Screen: screen,
		LoadProjects: func(context.Context) ([]history.Project, error) {
			select {
			case <-refreshEnabled:
				return renamedProjects, nil
			default:
				return initialProjects, nil
			}
		},
	})
	if err != nil {
		t.Fatalf("SelectSession error: %v", err)
	}
	if selection != nil {
		t.Fatalf("selection = %#v, want nil after quitting", selection)
	}
}

func TestHandleKeyCtrlNStartsNewSessionInProject(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	dir := t.TempDir()
	project := history.Project{
		Key:  "one",
		Path: dir,
		Sessions: []history.Session{
			{SessionID: "sess-5", Summary: "hello"},
		},
	}
	state := newTestState([]history.Project{project})
	state.proxyEnabled = true

	selection, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlN, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection == nil || selection.Cwd != dir || selection.Session.SessionID != "" {
		t.Fatalf("expected new session in %s, got %#v", dir, selection)
	}
	if !selection.UseProxy {
		t.Fatalf("expected proxy enabled")
	}
}

func TestHandleKeyCtrlNIgnoredWithoutCwd(t *testing.T) {
	screen := newTestScreen(t, 80, 20)
	state := newTestState(nil)

	selection, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlN, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection != nil {
		t.Fatalf("expected no selection, got %#v", selection)
	}
}

func TestHandleKeyProxyToggleRequiresConfig(t *testing.T) {
	screen := newTestScreen(t, 80, 20)
	state := newTestState([]history.Project{{Key: "one", Path: "/tmp"}})
	state.proxyEnabled = false
	state.proxyConfigured = false

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlP, 0, 0))
	var toggle ProxyToggleRequested
	if !errors.As(err, &toggle) {
		t.Fatalf("expected proxy toggle error, got %v", err)
	}
	if !toggle.Enable || !toggle.RequireConfig {
		t.Fatalf("expected enable=true requireConfig=true, got %+v", toggle)
	}
}

func TestHandleKeyProxyToggleDisablesProxy(t *testing.T) {
	screen := newTestScreen(t, 80, 20)
	state := newTestState([]history.Project{{Key: "one", Path: "/tmp"}})
	state.proxyEnabled = true
	state.proxyConfigured = true

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlP, 0, 0))
	var toggle ProxyToggleRequested
	if !errors.As(err, &toggle) {
		t.Fatalf("expected proxy toggle error, got %v", err)
	}
	if toggle.Enable || toggle.RequireConfig {
		t.Fatalf("expected enable=false requireConfig=false, got %+v", toggle)
	}
}

func TestPreviewPageDownScrollsWhenFocused(t *testing.T) {
	screen := newTestScreen(t, 60, 12)
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{
			{SessionID: "sess-3", Summary: "long summary to force wrapping and scrolling"},
		},
	}
	state := newTestState([]history.Project{project})
	state.focus = "preview"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 1
	state.previewCache[previewCacheKey(&project.Sessions[0], nil)] = previewCacheEntry{text: strings.Repeat("line ", 80)}

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyPgDn, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if state.previewState.scroll == 0 {
		t.Fatalf("expected preview scroll to move")
	}
}

func TestPreviewArrowKeysScrollWhenFocused(t *testing.T) {
	screen := newTestScreen(t, 60, 12)
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{
			{SessionID: "sess-arrow", Summary: "long summary to force wrapping and scrolling"},
		},
	}
	state := newTestState([]history.Project{project})
	state.focus = "preview"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 1
	state.previewCache[previewCacheKey(&project.Sessions[0], nil)] = previewCacheEntry{text: strings.Repeat("line ", 80)}

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyDown, 0, 0))
	if err != nil {
		t.Fatalf("handleKey KeyDown error: %v", err)
	}
	if state.previewState.scroll != 1 {
		t.Fatalf("expected KeyDown to scroll preview by one line, got %d", state.previewState.scroll)
	}

	_, err = handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyUp, 0, 0))
	if err != nil {
		t.Fatalf("handleKey KeyUp error: %v", err)
	}
	if state.previewState.scroll != 0 {
		t.Fatalf("expected KeyUp to scroll preview back to the top, got %d", state.previewState.scroll)
	}
}

func TestDisplayWidthHelpers(t *testing.T) {
	txt := "中文ABC"
	if got := displayWidth(txt); got != 7 {
		t.Fatalf("expected display width 7, got %d", got)
	}
	if got := truncate(txt, 4); got != "中文" {
		t.Fatalf("expected truncate to 中文, got %q", got)
	}
	padded := padRight("中文", 6)
	if got := displayWidth(padded); got != 6 {
		t.Fatalf("expected padded width 6, got %d (%q)", got, padded)
	}
}

func TestPreviewSearchMatches(t *testing.T) {
	screen := newTestScreen(t, 80, 12)
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{
			{SessionID: "sess-4", Summary: "preview search"},
		},
	}
	state := newTestState([]history.Project{project})
	state.focus = "preview"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 1
	state.previewCache[previewCacheKey(&project.Sessions[0], nil)] = previewCacheEntry{text: "alpha\nbeta\nalpha"}

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyRune, '/', 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	for _, ch := range []rune("alpha") {
		_, err = handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyRune, ch, 0))
		if err != nil {
			t.Fatalf("handleKey error: %v", err)
		}
	}
	_, err = handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}

	previewCh := make(chan previewEvent, 1)
	if err := draw(screen, state, Options{}, previewCh); err != nil {
		t.Fatalf("draw error: %v", err)
	}
	if len(state.previewMatches) != 2 {
		t.Fatalf("expected 2 matches, got %d", len(state.previewMatches))
	}
}

func TestHandleKeyCtrlURequestsUpdateWhenAvailable(t *testing.T) {
	screen := newTestScreen(t, 80, 20)
	state := newTestState([]history.Project{{Key: "one", Path: "/tmp"}})
	state.updateStatus = &UpdateStatus{Supported: true, UpdateAvailable: true}

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlU, 0, 0))
	if !errors.As(err, &UpdateRequested{}) {
		t.Fatalf("expected update requested error, got %v", err)
	}
}

func TestHandleKeyCtrlURequestsUpdateWhenPreviewFocused(t *testing.T) {
	screen := newTestScreen(t, 60, 12)
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{
			{SessionID: "sess-ctrlu", Summary: "preview ctrl-u"},
		},
	}
	state := newTestState([]history.Project{project})
	state.focus = "preview"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 1
	state.updateStatus = &UpdateStatus{Supported: true, UpdateAvailable: true}

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlU, 0, 0))
	if !errors.As(err, &UpdateRequested{}) {
		t.Fatalf("expected update requested error, got %v", err)
	}
}

func TestHandleKeyCtrlUIgnoredWhenNoUpdate(t *testing.T) {
	screen := newTestScreen(t, 80, 20)
	state := newTestState([]history.Project{{Key: "one", Path: "/tmp"}})
	state.updateStatus = &UpdateStatus{Supported: true, UpdateAvailable: false}

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlU, 0, 0))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestDrawShowsUpdateHintWhenAvailable(t *testing.T) {
	screen := newTestScreen(t, 120, 20)
	state := newTestState([]history.Project{})
	state.updateStatus = &UpdateStatus{Supported: true, UpdateAvailable: true}

	previewCh := make(chan previewEvent, 1)
	if err := draw(screen, state, Options{Version: "1.0.0"}, previewCh); err != nil {
		t.Fatalf("draw error: %v", err)
	}

	_, h := screen.Size()
	line := readScreenLine(screen, h-2)
	if !strings.Contains(line, "Ctrl+U upgrade") {
		t.Fatalf("expected update hint in status line, got %q", strings.TrimSpace(line))
	}
}

func TestDrawShowsUpdateErrorWhenCheckFails(t *testing.T) {
	screen := newTestScreen(t, 160, 20)
	state := newTestState([]history.Project{})
	state.updateStatus = &UpdateStatus{Supported: false, Error: "network timeout"}
	state.updateErrorUntil = time.Now().Add(updateErrorDisplayDuration)

	previewCh := make(chan previewEvent, 1)
	if err := draw(screen, state, Options{Version: "1.0.0"}, previewCh); err != nil {
		t.Fatalf("draw error: %v", err)
	}

	_, h := screen.Size()
	line := readScreenLine(screen, h-2)
	if !strings.Contains(line, "Update check failed: network timeout") {
		t.Fatalf("expected update error in status line, got %q", strings.TrimSpace(line))
	}
	if !strings.Contains(line, "update failed") {
		t.Fatalf("expected update failed hint in status line, got %q", strings.TrimSpace(line))
	}
}

func TestDrawHidesUpdateErrorAfterTimeout(t *testing.T) {
	screen := newTestScreen(t, 160, 20)
	state := newTestState([]history.Project{{Key: "one", Path: "/tmp"}})
	state.updateStatus = &UpdateStatus{Supported: false, Error: "network timeout"}
	state.updateErrorUntil = time.Now().Add(-time.Second)

	previewCh := make(chan previewEvent, 1)
	if err := draw(screen, state, Options{Version: "1.0.0"}, previewCh); err != nil {
		t.Fatalf("draw error: %v", err)
	}

	_, h := screen.Size()
	line := readScreenLine(screen, h-2)
	if strings.Contains(line, "Update check failed") {
		t.Fatalf("expected update error to be hidden, got %q", strings.TrimSpace(line))
	}
	if strings.Contains(line, "update failed") {
		t.Fatalf("expected update failed hint to be hidden, got %q", strings.TrimSpace(line))
	}
}

func TestDrawShowsLoadingStatusWhenProjectsLoading(t *testing.T) {
	screen := newTestScreen(t, 160, 20)
	state := newTestState(nil)
	state.loadingProjects = true

	previewCh := make(chan previewEvent, 1)
	if err := draw(screen, state, Options{}, previewCh); err != nil {
		t.Fatalf("draw error: %v", err)
	}

	_, h := screen.Size()
	line := readScreenLine(screen, h-2)
	if !strings.Contains(line, "Loading Pi session history...") {
		t.Fatalf("expected loading hint in status line, got %q", strings.TrimSpace(line))
	}
	if !strings.Contains(line, "Elapsed:") {
		t.Fatalf("expected elapsed time in loading state, got %q", strings.TrimSpace(line))
	}
}

func TestDrawShowsLoadingRowsWhenProjectsLoading(t *testing.T) {
	screen := newTestScreen(t, 160, 20)
	state := newTestState(nil)
	state.loadingProjects = true
	state.loadingStartedAt = time.Now().Add(-1500 * time.Millisecond)

	previewCh := make(chan previewEvent, 1)
	if err := draw(screen, state, Options{}, previewCh); err != nil {
		t.Fatalf("draw error: %v", err)
	}

	line1 := readScreenLine(screen, 1)
	line2 := readScreenLine(screen, 2)
	line3 := readScreenLine(screen, 3)
	if !strings.Contains(line1, "Loading Pi session history...") {
		t.Fatalf("expected loading rows in list panes, got %q", strings.TrimSpace(line1))
	}
	if !strings.Contains(line2, "Large histories can take a while.") {
		t.Fatalf("expected loading hint in list panes, got %q", strings.TrimSpace(line2))
	}
	if !strings.Contains(line3, "Elapsed: ") {
		t.Fatalf("expected elapsed line in list panes, got %q", strings.TrimSpace(line3))
	}
}

func TestDrawPreservesExistingRowsWhileProjectsLoading(t *testing.T) {
	screen := newTestScreen(t, 160, 20)
	state := newTestState([]history.Project{{
		Key:  "proj-1",
		Path: "/tmp/visible-project",
	}})
	state.loadingProjects = true
	state.loadingStartedAt = time.Now().Add(-1500 * time.Millisecond)

	previewCh := make(chan previewEvent, 1)
	if err := draw(screen, state, Options{}, previewCh); err != nil {
		t.Fatalf("draw error: %v", err)
	}

	line1 := readScreenLine(screen, 1)
	if strings.Contains(line1, "Loading Pi session history...") {
		t.Fatalf("expected existing rows to remain visible, got %q", strings.TrimSpace(line1))
	}
	if !strings.Contains(line1, "visible-project") {
		t.Fatalf("expected existing project row to remain visible, got %q", strings.TrimSpace(line1))
	}
}

func TestLoadingRowsRespectViewHeight(t *testing.T) {
	state := newTestState(nil)
	state.loadingProjects = true
	state.loadingStartedAt = time.Now().Add(-1500 * time.Millisecond)

	rows := loadingRows(state, 1)
	if len(rows) != 1 {
		t.Fatalf("expected one row, got %d", len(rows))
	}
	if !strings.Contains(rows[0].label, "Loading Pi session history...") {
		t.Fatalf("unexpected primary loading row: %#v", rows[0])
	}

	rows = loadingRows(state, 2)
	if len(rows) != 2 {
		t.Fatalf("expected two rows, got %d", len(rows))
	}
	if rows[1].label != "Large histories can take a while." {
		t.Fatalf("unexpected secondary loading row: %#v", rows[1])
	}

	rows = loadingRows(state, 3)
	if len(rows) != 3 {
		t.Fatalf("expected three rows, got %d", len(rows))
	}
	if !strings.HasPrefix(rows[2].label, "Elapsed: ") {
		t.Fatalf("unexpected elapsed loading row: %#v", rows[2])
	}
}

func TestFormatLoadingElapsedThresholds(t *testing.T) {
	if got := formatLoadingElapsed(950 * time.Millisecond); got != "950ms" {
		t.Fatalf("expected milliseconds formatting, got %q", got)
	}
	if got := formatLoadingElapsed(1500 * time.Millisecond); got != "1.5s" {
		t.Fatalf("expected fractional seconds formatting, got %q", got)
	}
	if got := formatLoadingElapsed(12*time.Second + 300*time.Millisecond); got != "12s" {
		t.Fatalf("expected whole seconds formatting, got %q", got)
	}
}

func TestDrawShowsChildSessionToggleHint(t *testing.T) {
	screen := newTestScreen(t, 160, 20)
	state := newTestState([]history.Project{{Key: "one", Path: "/tmp"}})

	previewCh := make(chan previewEvent, 1)
	if err := draw(screen, state, Options{}, previewCh); err != nil {
		t.Fatalf("draw error: %v", err)
	}

	_, h := screen.Size()
	line := readScreenLine(screen, h-2)
	if !strings.Contains(line, "Ctrl+O: forks") {
		t.Fatalf("expected child hint in status line, got %q", strings.TrimSpace(line))
	}
}

func TestCtrlKRequestsSkillsMenu(t *testing.T) {
	screen := newTestScreen(t, 80, 20)
	state := newTestState([]history.Project{{Key: "one", Path: "/tmp"}})

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlK, 0, 0))
	if err == nil {
		t.Fatal("Ctrl+K error = nil, want SkillsRequested")
	}
	var req SkillsRequested
	if !errors.As(err, &req) {
		t.Fatalf("Ctrl+K error = %T %v, want SkillsRequested", err, err)
	}
}

func TestPreviewCacheKeySeparatesSessionAndChildSession(t *testing.T) {
	session := history.Session{SessionID: "sess-1", FilePath: "/tmp/sess-1.jsonl"}
	child := history.ChildSession{SessionID: "agent-1", FilePath: "/tmp/agent-1.jsonl"}

	sessionKey := previewCacheKey(&session, nil)
	childKey := previewCacheKey(&session, &child)

	if sessionKey == "" || childKey == "" {
		t.Fatalf("expected non-empty cache keys")
	}
	if sessionKey == childKey {
		t.Fatalf("expected different cache keys, got %q", sessionKey)
	}
	if !strings.HasPrefix(childKey, "child:") {
		t.Fatalf("expected child cache key, got %q", childKey)
	}
}

func TestPreviewCacheKeyFallsBackToFilePath(t *testing.T) {
	session := history.Session{FilePath: "/tmp/sess-1.jsonl"}
	key := previewCacheKey(&session, nil)
	if key == "" || !strings.HasPrefix(key, "session:") {
		t.Fatalf("expected session cache key from file path, got %q", key)
	}

	child := history.ChildSession{FilePath: "/tmp/agent-1.jsonl"}
	subKey := previewCacheKey(&session, &child)
	if subKey == "" || !strings.HasPrefix(subKey, "child:") {
		t.Fatalf("expected child cache key from file path, got %q", subKey)
	}
}

func TestHandleKeyEnterOpensFork(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	now := time.Now()
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{{
			SessionID:  "sess-1",
			ModifiedAt: now,
			Children:   []history.ChildSession{{SessionID: "agent-1", ModifiedAt: now}},
		}},
	}
	state := newTestState([]history.Project{project})
	state.focus = "sessions"
	state.lastListFocus = "sessions"
	state.expandedSessions["sess-1"] = true
	state.sessionState.selected = 2

	selection, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection == nil || selection.Session.SessionID != "agent-1" {
		t.Fatalf("expected fork session agent-1, got %#v", selection)
	}
}
