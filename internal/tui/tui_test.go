package tui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func newTestScreen(t *testing.T, w, h int) tcell.Screen {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatalf("init screen: %v", err)
	}
	screen.SetSize(w, h)
	t.Cleanup(func() { screen.Fini() })
	return screen
}

type sizedScreen struct {
	tcell.Screen
	initDone       chan struct{}
	observedEvents chan<- tcell.Event
	frames         chan struct{}
}

func (s *sizedScreen) Init() error {
	if err := s.Screen.Init(); err != nil {
		return err
	}
	s.Screen.SetSize(80, 24)
	if s.initDone != nil {
		close(s.initDone)
	}
	return nil
}

func (s *sizedScreen) Show() {
	s.Screen.Show()
	select {
	case s.frames <- struct{}{}:
	default:
	}
}

func (s *sizedScreen) framesShown() <-chan struct{} { return s.frames }

func (s *sizedScreen) PollEvent() tcell.Event {
	ev := s.Screen.PollEvent()
	if s.observedEvents != nil {
		select {
		case s.observedEvents <- ev:
		default:
		}
	}
	return ev
}

type failLoadPostEventOnceScreen struct {
	*sizedScreen
	mu            sync.Mutex
	failLoadPosts int
}

func (s *failLoadPostEventOnceScreen) PostEvent(ev tcell.Event) error {
	if uiEv, ok := ev.(*uiEvent); ok && uiEv.kind == "load" {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.failLoadPosts > 0 {
			s.failLoadPosts--
			return tcell.ErrEventQFull
		}
	}
	return s.Screen.PostEvent(ev)
}

type alwaysFullPostEventScreen struct {
	tcell.Screen
}

func (s *alwaysFullPostEventScreen) PostEvent(tcell.Event) error {
	return tcell.ErrEventQFull
}

func newSelectSessionTestScreen(t *testing.T) (tcell.Screen, <-chan struct{}) {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	initDone := make(chan struct{})
	return &sizedScreen{Screen: screen, initDone: initDone, frames: make(chan struct{}, 1)}, initDone
}

func newObservedSelectSessionTestScreen(t *testing.T) (tcell.Screen, <-chan struct{}, <-chan tcell.Event) {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	initDone := make(chan struct{})
	observedEvents := make(chan tcell.Event, 64)
	return &sizedScreen{Screen: screen, initDone: initDone, frames: make(chan struct{}, 1), observedEvents: observedEvents}, initDone, observedEvents
}

func selectorTestContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(t.Context(), deadline)
	}
	return context.WithCancel(t.Context())
}

func selectorTestDone(t *testing.T) <-chan struct{} {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		// Worker cleanup still needs its deadline after testing cancels t.Context.
		ctx, cancel := context.WithDeadline(context.WithoutCancel(t.Context()), deadline)
		t.Cleanup(cancel)
		return ctx.Done()
	}
	return nil
}

func waitForScreenInit(t *testing.T, initDone <-chan struct{}) {
	t.Helper()
	select {
	case <-initDone:
	case <-selectorTestDone(t):
		t.Fatal("timeout waiting for screen init")
	}
}

func waitForScreenContains(t *testing.T, screen tcell.Screen, want string) {
	t.Helper()
	deadline := selectorTestDone(t)
	frames := screen.(interface{ framesShown() <-chan struct{} }).framesShown()
	for {
		_, h := screen.Size()
		for y := 0; y < h; y++ {
			if strings.Contains(readScreenLine(screen, y), want) {
				return
			}
		}
		select {
		case <-frames:
		case <-deadline:
			t.Fatalf("screen did not contain %q", want)
		}
	}
}

func waitForSelectSessionUIEvent(ctx context.Context, events <-chan tcell.Event, want string) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev := <-events:
			uiEv, ok := ev.(*uiEvent)
			if ok && uiEv.kind == want {
				return nil
			}
		}
	}
}

func waitForSelectSessionKey(ctx context.Context, events <-chan tcell.Event, want tcell.Key, wantRune rune) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev := <-events:
			key, ok := ev.(*tcell.EventKey)
			if ok && key.Key() == want && key.Rune() == wantRune {
				return nil
			}
		}
	}
}

func postEventsAfterInit(initDone <-chan struct{}, screen tcell.Screen, events ...tcell.Event) {
	go func() {
		<-initDone
		for _, event := range events {
			screen.PostEvent(event)
		}
	}()
}

func newTestState(projects []history.Project) *uiState {
	return &uiState{
		now:               func() time.Time { return time.Unix(1_700_000_000, 0) },
		projects:          projects,
		focus:             "projects",
		lastListFocus:     "projects",
		expandedSessions:  map[string]bool{},
		previewCache:      map[string]previewCacheEntry{},
		previewError:      map[string]previewErrorEntry{},
		previewLoading:    map[string]previewCacheMeta{},
		previewLinesCache: map[string]previewLinesCacheEntry{},
	}
}

func resolveSelectionForTest(state *uiState, opts Options) {
	projects := filterProjects(buildProjectItems(state.projects, opts.DefaultCwd), state.projectFilter)
	resolveSelectionForDraw(state, projects)
}

func TestHandleKeyQuit(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	state := newTestState([]history.Project{{Key: "one", Path: "/tmp"}})

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyRune, 'q', 0))
	if !errors.Is(err, errQuit) {
		t.Fatalf("expected quit error, got %v", err)
	}
}

func TestHandleKeyJKNavigation(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	state := newTestState([]history.Project{
		{Key: "one", Path: "/tmp/one"},
		{Key: "two", Path: "/tmp/two"},
	})

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyRune, 'j', 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if state.projectState.selected != 1 {
		t.Fatalf("expected selection=1, got %d", state.projectState.selected)
	}

	_, err = handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyRune, 'k', 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if state.projectState.selected != 0 {
		t.Fatalf("expected selection=0, got %d", state.projectState.selected)
	}
}

func TestHandleKeyEnterSelectsSession(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	now := time.Now()
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{
			{SessionID: "sess-1", Summary: "hello", ModifiedAt: now},
		},
	}
	state := newTestState([]history.Project{project})
	state.focus = "sessions"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 1

	selection, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection == nil || selection.Action != SelectionActionOpen || selection.RowKind != SelectionRowKindMain || selection.SourceSession.HeaderID != "sess-1" || selection.Session.SessionID != "sess-1" {
		t.Fatalf("expected session sess-1, got %#v", selection)
	}
	if selection.UseProxy {
		t.Fatalf("expected proxy to be disabled by default")
	}
}

func TestHandleKeyEnterOpensTopLevelForkSession(t *testing.T) {
	now := time.Now()
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{
			{SessionID: "parent", Summary: "parent", ModifiedAt: now},
			{SessionID: "fork", ParentSessionID: "parent", Summary: "fork", ModifiedAt: now},
		},
	}
	state := newTestState([]history.Project{project})
	state.focus = "sessions"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 2 // new-agent row, parent, fork

	selection, err := handleKey(context.Background(), newTestScreen(t, 120, 40), state, Options{}, tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection == nil || selection.Action != SelectionActionOpen || selection.RowKind != SelectionRowKindMain ||
		selection.SourceSession.HeaderID != "fork" || selection.Session.SessionID != "fork" || selection.Session.ParentSessionID != "parent" {
		t.Fatalf("fork selection = %#v, want fork thread with retained parent", selection)
	}
}

func TestHandleKeyForksOnlyMainSession(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	now := time.Now()
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{
			{SessionID: "sess-1", Summary: "hello", ModifiedAt: now, Children: []history.ChildSession{{SessionID: "agent-1", ParentSessionID: "sess-1", ModifiedAt: now}}},
		},
	}
	state := newTestState([]history.Project{project})
	state.focus = "sessions"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 1

	selection, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyRune, 'f', 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection == nil || selection.Action != SelectionActionFork || selection.RowKind != SelectionRowKindMain || selection.SourceSession.HeaderID != "sess-1" || selection.Session.SessionID != "sess-1" {
		t.Fatalf("fork selection = %#v", selection)
	}

	if _, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlO, 0, 0)); err != nil {
		t.Fatal(err)
	}
	state.sessionState.selected = 2
	selection, err = handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyRune, 'f', 0))
	if err != nil {
		t.Fatalf("child handleKey error: %v", err)
	}
	if selection != nil {
		t.Fatalf("child fork selection = %#v, want nil", selection)
	}
}

func TestBuildSessionItemsUsesPiThreadName(t *testing.T) {
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{{
			SessionID:   "sess-renamed",
			ThreadName:  "renamed thread",
			FirstPrompt: "original prompt",
		}},
	}

	items := buildSessionItems(project, nil)
	if len(items) != 2 {
		t.Fatalf("items = %d, want new-agent row plus one session", len(items))
	}
	if !strings.Contains(items[1].label, "renamed thread") {
		t.Fatalf("session label = %q, want renamed thread", items[1].label)
	}
	if strings.Contains(items[1].label, "original prompt") {
		t.Fatalf("session label = %q, should not use original prompt", items[1].label)
	}
}

func TestHandleKeyCtrlJSelectsSession(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{
			{SessionID: "sess-2", Summary: "hello"},
		},
	}
	state := newTestState([]history.Project{project})
	state.focus = "sessions"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 1

	selection, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlJ, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection == nil || selection.Session.SessionID != "sess-2" {
		t.Fatalf("expected session sess-2, got %#v", selection)
	}
	if selection.UseProxy {
		t.Fatalf("expected proxy to be disabled by default")
	}
}

func TestNewSessionCwdPrefersProjectPath(t *testing.T) {
	project := history.Project{Path: "/tmp/project"}
	if got := newSessionCwd(project, "/tmp/default"); got != "/tmp/project" {
		t.Fatalf("expected project path, got %q", got)
	}
}

func TestNewSessionCwdUsesDefaultWhenNoProjectPath(t *testing.T) {
	project := history.Project{}
	if got := newSessionCwd(project, "/tmp/default"); got != "/tmp/default" {
		t.Fatalf("expected default path, got %q", got)
	}
}

func TestNewSessionCwdEmptyWhenNoPaths(t *testing.T) {
	project := history.Project{}
	if got := newSessionCwd(project, ""); got != "" {
		t.Fatalf("expected empty path, got %q", got)
	}
}

func TestBuildProjectItemsPinsCurrent(t *testing.T) {
	cwd := t.TempDir()
	projects := []history.Project{{Path: "/tmp/other"}}
	items := buildProjectItems(projects, cwd)
	if len(items) == 0 || !items[0].isCurrent {
		t.Fatalf("expected current project first, got %#v", items)
	}
	if items[0].project.Path != cwd {
		t.Fatalf("expected current path %s, got %s", cwd, items[0].project.Path)
	}
	if items[0].label != cwd {
		t.Fatalf("expected raw search label %q, got %q", cwd, items[0].label)
	}
}

func TestBuildProjectItemsMarksExistingCurrent(t *testing.T) {
	cwd := t.TempDir()
	projects := []history.Project{{Path: cwd}, {Path: "/tmp/other"}}
	items := buildProjectItems(projects, cwd)
	if len(items) == 0 || !items[0].isCurrent {
		t.Fatalf("expected current project first, got %#v", items)
	}
}

func TestBuildProjectItemsSortsByRecentActivity(t *testing.T) {
	now := time.Now()
	older := history.Project{
		Path: "/tmp/older",
		Sessions: []history.Session{{
			SessionID:  "sess-1",
			ModifiedAt: now.Add(-2 * time.Hour),
		}},
	}
	newer := history.Project{
		Path: "/tmp/newer",
		Sessions: []history.Session{{
			SessionID:  "sess-2",
			ModifiedAt: now,
		}},
	}

	items := buildProjectItems([]history.Project{older, newer}, "")
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	if items[0].project.Path != newer.Path {
		t.Fatalf("expected newer project first, got %q", items[0].project.Path)
	}
	if items[1].project.Path != older.Path {
		t.Fatalf("expected older project second, got %q", items[1].project.Path)
	}
}

func TestBuildProjectItemsSortsByChildSessionActivity(t *testing.T) {
	now := time.Now()
	withChildSession := history.Project{
		Path: "/tmp/with-child",
		Sessions: []history.Session{{
			SessionID:  "sess-1",
			ModifiedAt: now.Add(-2 * time.Hour),
			Children: []history.ChildSession{{
				SessionID:  "sub-1",
				ModifiedAt: now,
			}},
		}},
	}
	regular := history.Project{
		Path: "/tmp/regular",
		Sessions: []history.Session{{
			SessionID:  "sess-2",
			ModifiedAt: now.Add(-time.Hour),
		}},
	}

	items := buildProjectItems([]history.Project{regular, withChildSession}, "")
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	if items[0].project.Path != withChildSession.Path {
		t.Fatalf("expected child-active project first, got %q", items[0].project.Path)
	}
}

func TestFilterProjectsKeepsCurrentVisible(t *testing.T) {
	cwd := t.TempDir()
	items := buildProjectItems([]history.Project{{Path: "/tmp/other"}}, cwd)
	filtered := filterProjects(items, "nomatch")
	found := false
	for _, it := range filtered {
		if it.isCurrent {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected current project to remain visible")
	}
}

func TestBuildSessionItemsIncludesNewAgent(t *testing.T) {
	project := history.Project{Sessions: []history.Session{{SessionID: "sess-1"}}}
	items := buildSessionItems(project, nil)
	if len(items) == 0 || items[0].kind != sessionItemNew {
		t.Fatalf("expected new agent item first, got %#v", items)
	}
}

func TestFilterSessionsKeepsNewAgent(t *testing.T) {
	project := history.Project{Sessions: []history.Session{{SessionID: "sess-1"}}}
	items := buildSessionItems(project, nil)
	filtered := filterSessions(items, "nomatch")
	if len(filtered) == 0 || filtered[0].kind != sessionItemNew {
		t.Fatalf("expected new agent item to remain visible")
	}
}

func TestBuildSessionItemsShowsChildSessionMarkers(t *testing.T) {
	now := time.Now()
	project := history.Project{
		Sessions: []history.Session{{
			SessionID:  "sess-1",
			ModifiedAt: now,
			Children:   []history.ChildSession{{SessionID: "agent-1", ModifiedAt: now}},
		}},
	}

	collapsed := buildSessionItems(project, map[string]bool{})
	if len(collapsed) < 2 {
		t.Fatalf("expected main session row, got %#v", collapsed)
	}
	if !strings.HasPrefix(collapsed[1].label, "[+] ") {
		t.Fatalf("expected collapsed marker, got %q", collapsed[1].label)
	}

	expanded := buildSessionItems(project, map[string]bool{"sess-1": true})
	if len(expanded) < 3 {
		t.Fatalf("expected child row when expanded, got %#v", expanded)
	}
	if !strings.HasPrefix(expanded[1].label, "[-] ") {
		t.Fatalf("expected expanded marker, got %q", expanded[1].label)
	}
	if expanded[2].kind != sessionItemChildSession {
		t.Fatalf("expected child row, got %#v", expanded[2])
	}
}

func TestBuildSessionItemsNoMarkerWithoutChildren(t *testing.T) {
	project := history.Project{
		Sessions: []history.Session{{SessionID: "sess-1"}},
	}
	items := buildSessionItems(project, map[string]bool{})
	if len(items) < 2 {
		t.Fatalf("expected main session row, got %#v", items)
	}
	if !strings.HasPrefix(items[1].label, "   ") {
		t.Fatalf("expected empty marker, got %q", items[1].label)
	}
}

func TestBuildStatusLinesKeepsGroups(t *testing.T) {
	segments := []statusSegment{{
		text:  "A: one  B: two  C: three",
		style: tcell.StyleDefault,
	}}
	lines := buildStatusLines(12, segments, "", false)
	got := flattenStatusGroups(lines)
	want := []string{"A: one", "B: two", "C: three"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected groups: %#v", got)
	}
}

func TestHandleKeyCtrlOTogglesChildren(t *testing.T) {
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
	state.sessionState.selected = 1

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlO, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if !state.expandedSessions["sess-1"] {
		t.Fatalf("expected session to be expanded")
	}
	if state.sessionState.selected != 1 {
		t.Fatalf("expected selection to stay on parent, got %d", state.sessionState.selected)
	}

	_, err = handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlO, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if state.expandedSessions["sess-1"] {
		t.Fatalf("expected session to be collapsed")
	}
}

func TestHandleKeyCtrlOFromChildSessionSelectsParent(t *testing.T) {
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

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlO, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if state.expandedSessions["sess-1"] {
		t.Fatalf("expected session to be collapsed")
	}
	if state.sessionState.selected != 1 {
		t.Fatalf("expected selection to move to parent, got %d", state.sessionState.selected)
	}
}

func TestHandleKeyCtrlOIgnoredWhenNotSessions(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{{
			SessionID: "sess-1",
			Children:  []history.ChildSession{{SessionID: "agent-1"}},
		}},
	}
	state := newTestState([]history.Project{project})
	state.focus = "projects"
	state.lastListFocus = "projects"

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlO, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if len(state.expandedSessions) != 0 {
		t.Fatalf("expected no expansion when not in sessions")
	}
}

func TestHandleKeyCtrlOIgnoredOnNewAgent(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	project := history.Project{
		Key:  "one",
		Path: "/tmp/one",
		Sessions: []history.Session{{
			SessionID: "sess-1",
			Children:  []history.ChildSession{{SessionID: "agent-1"}},
		}},
	}
	state := newTestState([]history.Project{project})
	state.focus = "sessions"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 0

	_, err := handleKey(context.Background(), screen, state, Options{}, tcell.NewEventKey(tcell.KeyCtrlO, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if len(state.expandedSessions) != 0 {
		t.Fatalf("expected no expansion from new agent row")
	}
}

func TestBuildStatusLinesReservesRightLabel(t *testing.T) {
	segments := []statusSegment{{
		text:  "A: one  B: two  C: three  D: four",
		style: tcell.StyleDefault,
	}}
	width := 20
	right := "v0.0.18"
	lines := buildStatusLines(width, segments, right, false)
	if len(lines) == 0 {
		t.Fatalf("expected status lines")
	}
	last := lines[len(lines)-1]
	if last.right != right {
		t.Fatalf("expected right label %q, got %q", right, last.right)
	}
	maxLeft := width - displayWidth(right)
	if maxLeft < 0 {
		maxLeft = 0
	}
	if lineWidthGroups(last.groups) > maxLeft {
		t.Fatalf("expected last line width <= %d, got %d", maxLeft, lineWidthGroups(last.groups))
	}
}

func flattenStatusGroups(lines []statusLine) []string {
	var out []string
	for _, line := range lines {
		for _, group := range line.groups {
			out = append(out, group.text)
		}
	}
	return out
}
