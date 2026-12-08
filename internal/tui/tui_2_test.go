package tui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func TestHandleKeyEnterStartsNewSessionWhenNoHistory(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	dir := t.TempDir()
	state := newTestState(nil)

	selection, err := handleKey(context.Background(), screen, state, Options{DefaultCwd: dir}, tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection == nil || selection.Cwd != dir || selection.Session.SessionID != "" {
		t.Fatalf("expected new session in %s, got %#v", dir, selection)
	}
}

func TestHandleKeyEnterIgnoredWhileProjectsLoading(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	state := newTestState(nil)
	state.loadingProjects = true

	selection, err := handleKey(context.Background(), screen, state, Options{DefaultCwd: t.TempDir()}, tcell.NewEventKey(tcell.KeyEnter, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection != nil {
		t.Fatalf("expected no selection while projects are loading, got %#v", selection)
	}
}

func TestHandleKeyCtrlNStartsDefaultSessionWhileProjectsLoading(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	state := newTestState(nil)
	state.loadingProjects = true

	dir := t.TempDir()
	selection, err := handleKey(context.Background(), screen, state, Options{DefaultCwd: dir}, tcell.NewEventKey(tcell.KeyCtrlN, 0, 0))
	if err != nil {
		t.Fatalf("handleKey error: %v", err)
	}
	if selection == nil || selection.Cwd != dir || selection.Session.SessionID != "" {
		t.Fatalf("expected a new session in the default directory while loading, got %#v", selection)
	}
}

func TestRefreshStateUpdatesOrPreserves(t *testing.T) {
	t.Run("preserves projects on error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		state := newTestState([]history.Project{{Key: "one"}})
		opts := Options{
			LoadProjects: func(ctx context.Context) ([]history.Project, error) {
				return nil, ctx.Err()
			},
		}
		refreshState(ctx, state, opts)
		if !errors.Is(state.loadError, context.Canceled) {
			t.Fatalf("expected canceled error, got %v", state.loadError)
		}
		if len(state.projects) != 1 || state.projects[0].Key != "one" {
			t.Fatalf("expected projects to remain unchanged, got %#v", state.projects)
		}
	})

	t.Run("resets selection state on success", func(t *testing.T) {
		state := newTestState([]history.Project{{Key: "old"}})
		state.projectState.selected = 3
		state.sessionState.selected = 2
		state.previewState.scroll = 5
		opts := Options{
			LoadProjects: func(ctx context.Context) ([]history.Project, error) {
				return []history.Project{{Key: "new"}}, nil
			},
		}
		refreshState(context.Background(), state, opts)
		if state.loadError != nil {
			t.Fatalf("expected no error, got %v", state.loadError)
		}
		if len(state.projects) != 1 || state.projects[0].Key != "new" {
			t.Fatalf("expected projects to be updated, got %#v", state.projects)
		}
		if state.projectState.selected != 0 || state.sessionState.selected != 0 || state.previewState.scroll != 0 {
			t.Fatalf("expected state to be reset, got %#v %#v %#v", state.projectState, state.sessionState, state.previewState)
		}
	})

	t.Run("preserves selection state on auto refresh", func(t *testing.T) {
		state := newTestState([]history.Project{{Key: "one"}, {Key: "two"}})
		state.projectState.selected = 1
		state.sessionState.selected = 2
		state.sessionState.scroll = 1
		state.previewState.scroll = 5
		opts := Options{
			LoadProjects: func(ctx context.Context) ([]history.Project, error) {
				return []history.Project{{Key: "one"}, {Key: "two"}}, nil
			},
		}
		refreshStatePreserveSelection(context.Background(), state, opts)
		if state.loadError != nil {
			t.Fatalf("expected no error, got %v", state.loadError)
		}
		if state.projectState.selected != 1 || state.sessionState.selected != 2 || state.sessionState.scroll != 1 || state.previewState.scroll != 5 {
			t.Fatalf("expected selection to be preserved, got %#v %#v %#v", state.projectState, state.sessionState, state.previewState)
		}
	})
}

func TestRefreshStatePreservesSelectionIdentityAcrossListChanges(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)

	t.Run("newer session inserted before selection", func(t *testing.T) {
		project := history.Project{
			Key:  "project",
			Path: "/project",
			Sessions: []history.Session{
				{SessionID: "session-a", Summary: "A", ModifiedAt: base.Add(2 * time.Minute)},
				{SessionID: "session-b", Summary: "B", ModifiedAt: base.Add(time.Minute)},
			},
		}
		state := newTestState([]history.Project{project})
		state.sessionState = listState{selected: 2, scroll: 1}
		state.previewState.scroll = 5
		opts := Options{LoadProjects: func(context.Context) ([]history.Project, error) {
			project.Sessions = append([]history.Session{{
				SessionID: "session-new", Summary: "new", ModifiedAt: base.Add(3 * time.Minute),
			}}, project.Sessions...)
			return []history.Project{project}, nil
		}}

		resolveSelectionForTest(state, opts)
		refreshStatePreserveSelection(context.Background(), state, opts)
		resolveSelectionForTest(state, opts)

		if state.sessionState.selected != 3 {
			t.Fatalf("selected index = %d, want 3", state.sessionState.selected)
		}
		items := buildSessionItems(state.projects[0], state.expandedSessions)
		if items[state.sessionState.selected].session.SessionID != "session-b" {
			t.Fatalf("selected session = %q, want session-b", items[state.sessionState.selected].session.SessionID)
		}
		if state.sessionState.scroll != 1 || state.previewState.scroll != 5 {
			t.Fatalf("scroll state changed: sessions=%#v preview=%#v", state.sessionState, state.previewState)
		}
	})

	t.Run("existing session reordered after activity", func(t *testing.T) {
		project := history.Project{
			Key:  "project",
			Path: "/project",
			Sessions: []history.Session{
				{SessionID: "session-a", Summary: "A", ModifiedAt: base.Add(2 * time.Minute)},
				{SessionID: "session-b", Summary: "B", ModifiedAt: base.Add(time.Minute)},
			},
		}
		state := newTestState([]history.Project{project})
		state.sessionState.selected = 2
		opts := Options{LoadProjects: func(context.Context) ([]history.Project, error) {
			project.Sessions = []history.Session{
				{SessionID: "session-b", Summary: "B", ModifiedAt: base.Add(3 * time.Minute)},
				{SessionID: "session-a", Summary: "A", ModifiedAt: base.Add(2 * time.Minute)},
			}
			return []history.Project{project}, nil
		}}

		resolveSelectionForTest(state, opts)
		refreshStatePreserveSelection(context.Background(), state, opts)
		resolveSelectionForTest(state, opts)

		if state.sessionState.selected != 1 {
			t.Fatalf("selected index = %d, want 1", state.sessionState.selected)
		}
		items := buildSessionItems(state.projects[0], state.expandedSessions)
		if items[state.sessionState.selected].session.SessionID != "session-b" {
			t.Fatalf("selected session = %q, want session-b", items[state.sessionState.selected].session.SessionID)
		}
	})

	t.Run("project reordered after new activity", func(t *testing.T) {
		projectA := history.Project{
			Key: "project-a", Path: "/project-a",
			Sessions: []history.Session{{SessionID: "session-a", ModifiedAt: base.Add(3 * time.Minute)}},
		}
		projectB := history.Project{
			Key: "project-b", Path: "/project-b",
			Sessions: []history.Session{{SessionID: "session-b", ModifiedAt: base.Add(2 * time.Minute)}},
		}
		state := newTestState([]history.Project{projectA, projectB})
		state.projectState.selected = 1
		state.sessionState.selected = 1
		opts := Options{LoadProjects: func(context.Context) ([]history.Project, error) {
			projectB.Sessions[0].ModifiedAt = base.Add(4 * time.Minute)
			return []history.Project{projectA, projectB}, nil
		}}

		resolveSelectionForTest(state, opts)
		refreshStatePreserveSelection(context.Background(), state, opts)
		resolveSelectionForTest(state, opts)

		projects := buildProjectItems(state.projects, "")
		if state.projectState.selected != 0 || projects[state.projectState.selected].project.Key != "project-b" {
			t.Fatalf("selected project = index %d, project %q; want project-b at index 0", state.projectState.selected, projects[state.projectState.selected].project.Key)
		}
		items := buildSessionItems(projects[state.projectState.selected].project, state.expandedSessions)
		if items[state.sessionState.selected].session.SessionID != "session-b" {
			t.Fatalf("selected session = %q, want session-b", items[state.sessionState.selected].session.SessionID)
		}
	})

	t.Run("child inserted before selection", func(t *testing.T) {
		project := history.Project{
			Key: "project", Path: "/project",
			Sessions: []history.Session{{
				SessionID: "parent",
				Children: []history.ChildSession{
					{SessionID: "child-a"},
					{SessionID: "child-b"},
				},
			}},
		}
		state := newTestState([]history.Project{project})
		state.expandedSessions["parent"] = true
		state.sessionState.selected = 3
		opts := Options{LoadProjects: func(context.Context) ([]history.Project, error) {
			project.Sessions[0].Children = append([]history.ChildSession{{
				SessionID: "child-new",
			}}, project.Sessions[0].Children...)
			return []history.Project{project}, nil
		}}

		resolveSelectionForTest(state, opts)
		refreshStatePreserveSelection(context.Background(), state, opts)
		resolveSelectionForTest(state, opts)

		if state.sessionState.selected != 4 {
			t.Fatalf("selected index = %d, want 4", state.sessionState.selected)
		}
		items := buildSessionItems(state.projects[0], state.expandedSessions)
		if items[state.sessionState.selected].child.SessionID != "child-b" {
			t.Fatalf("selected child = %q, want child-b", items[state.sessionState.selected].child.SessionID)
		}
	})

	t.Run("filtered session list", func(t *testing.T) {
		project := history.Project{
			Key: "project", Path: "/project",
			Sessions: []history.Session{
				{SessionID: "session-hidden", Summary: "hidden"},
				{SessionID: "session-kept", Summary: "keep selected"},
			},
		}
		state := newTestState([]history.Project{project})
		state.sessionFilter = "keep"
		state.sessionState.selected = 1
		opts := Options{LoadProjects: func(context.Context) ([]history.Project, error) {
			project.Sessions = append([]history.Session{{SessionID: "session-new", Summary: "keep new"}}, project.Sessions...)
			return []history.Project{project}, nil
		}}

		resolveSelectionForTest(state, opts)
		refreshStatePreserveSelection(context.Background(), state, opts)
		resolveSelectionForTest(state, opts)

		items := filterSessions(buildSessionItems(state.projects[0], state.expandedSessions), state.sessionFilter)
		if state.sessionState.selected != 2 || items[state.sessionState.selected].session.SessionID != "session-kept" {
			t.Fatalf("selected filtered item = index %d, session %q; want session-kept at index 2", state.sessionState.selected, items[state.sessionState.selected].session.SessionID)
		}
	})

	t.Run("missing selection keeps positional fallback", func(t *testing.T) {
		project := history.Project{
			Key: "project", Path: "/project",
			Sessions: []history.Session{
				{SessionID: "session-a"},
				{SessionID: "session-b"},
			},
		}
		state := newTestState([]history.Project{project})
		state.sessionState.selected = 2
		opts := Options{LoadProjects: func(context.Context) ([]history.Project, error) {
			project.Sessions = project.Sessions[:1]
			return []history.Project{project}, nil
		}}

		resolveSelectionForTest(state, opts)
		refreshStatePreserveSelection(context.Background(), state, opts)
		resolveSelectionForTest(state, opts)

		if state.sessionState.selected != 1 {
			t.Fatalf("selected index = %d, want existing positional fallback clamped to 1", state.sessionState.selected)
		}
	})
}

func TestSelectionIdentityLookupDoesNotAllocate(t *testing.T) {
	const itemCount = 100
	projects := make([]projectItem, itemCount)
	sessions := make([]sessionItem, itemCount)
	for i := range itemCount {
		id := strconv.Itoa(i)
		projects[i] = projectItem{project: history.Project{Key: "project-" + id, Path: "/projects/project-" + id}}
		sessions[i] = sessionItem{kind: sessionItemMain, session: history.Session{SessionID: "session-" + id}}
	}
	projectTarget := projectIdentity(projects[itemCount-1].project)
	sessionTarget := sessionItemSelectionIdentity(sessions[itemCount-1])
	projectIdx := -1
	sessionIdx := -1
	allocations := testing.AllocsPerRun(1000, func() {
		projectIdx = findProjectSelectionIndex(projects, projectTarget)
		sessionIdx = findSessionSelectionIndex(sessions, sessionTarget)
	})
	if projectIdx != itemCount-1 || sessionIdx != itemCount-1 {
		t.Fatalf("identity lookup returned project=%d session=%d, want %d", projectIdx, sessionIdx, itemCount-1)
	}
	if allocations != 0 {
		t.Fatalf("identity lookup allocations = %.2f, want 0", allocations)
	}
}

func BenchmarkResolveSelectionForDrawLargeHistory(b *testing.B) {
	const projectCount = 100
	const sessionsPerProject = 100
	base := time.Unix(1_700_000_000, 0)
	projects := make([]history.Project, projectCount)
	for projectIdx := range projects {
		projectID := strconv.Itoa(projectIdx)
		projects[projectIdx] = history.Project{
			Key:  "project-" + projectID,
			Path: "/projects/project-" + projectID,
		}
		projects[projectIdx].Sessions = make([]history.Session, sessionsPerProject)
		for sessionIdx := range projects[projectIdx].Sessions {
			projects[projectIdx].Sessions[sessionIdx] = history.Session{
				SessionID:  "session-" + projectID + "-" + strconv.Itoa(sessionIdx),
				ModifiedAt: base.Add(time.Duration(projectIdx*sessionsPerProject+sessionIdx) * time.Second),
			}
		}
	}

	state := newTestState(projects)
	state.projectState.selected = projectCount / 2
	state.sessionState.selected = sessionsPerProject / 2
	projectItems := filterProjects(buildProjectItems(projects, ""), "")
	resolveSelectionForDraw(state, projectItems)
	selection := state.currentSelection
	resolveByPosition := func(state *uiState) {
		state.projectState.clamp(len(projectItems))
		project := selectedProject(projectItems, state.projectState.selected)
		sessions := filterSessions(buildSessionItems(project, state.expandedSessions), state.sessionFilter)
		state.sessionState.clamp(len(sessions))
		selectedSessionItem(sessions, state.sessionState.selected)
	}

	b.Run("position only baseline", func(b *testing.B) {
		baselineState := newTestState(projects)
		baselineState.projectState.selected = projectCount / 2
		baselineState.sessionState.selected = sessionsPerProject / 2
		b.ReportAllocs()
		for range b.N {
			resolveByPosition(baselineState)
		}
	})
	b.Run("without identity remap", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			state.pendingSelection = selectionIdentity{}
			resolveSelectionForDraw(state, projectItems)
		}
	})
	b.Run("with identity remap", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			state.pendingSelection = selection
			resolveSelectionForDraw(state, projectItems)
		}
	})
}

func TestHandleKeyRefreshIgnoredWhileProjectsLoading(t *testing.T) {
	screen := newTestScreen(t, 120, 40)

	for _, tc := range []struct {
		name string
		ev   *tcell.EventKey
	}{
		{name: "ctrl-r", ev: tcell.NewEventKey(tcell.KeyCtrlR, 0, 0)},
		{name: "rune-r", ev: tcell.NewEventKey(tcell.KeyRune, 'r', 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newTestState([]history.Project{{Key: "one"}})
			state.loadingProjects = true
			called := false
			selection, err := handleKey(context.Background(), screen, state, Options{
				LoadProjects: func(context.Context) ([]history.Project, error) {
					called = true
					return nil, nil
				},
			}, tc.ev)
			if err != nil {
				t.Fatalf("handleKey error: %v", err)
			}
			if selection != nil {
				t.Fatalf("expected no selection, got %#v", selection)
			}
			if called {
				t.Fatal("expected refresh to be ignored while projects are loading")
			}
		})
	}
}

func TestTextHelpers(t *testing.T) {
	t.Run("truncate enforces width", func(t *testing.T) {
		if got := truncate("hello", 0); got != "" {
			t.Fatalf("expected empty string, got %q", got)
		}
		if got := truncate("hello", 3); got != "hel" {
			t.Fatalf("expected truncation, got %q", got)
		}
		if got := truncate("hi", 5); got != "hi" {
			t.Fatalf("expected original string, got %q", got)
		}
	})

	t.Run("padRight pads to width", func(t *testing.T) {
		if got := padRight("hi", 4); got != "hi  " {
			t.Fatalf("expected padded string, got %q", got)
		}
		if got := padRight("hello", 3); got != "hello" {
			t.Fatalf("expected no padding, got %q", got)
		}
	})

	t.Run("versionLabel prefixes and normalizes", func(t *testing.T) {
		if got := versionLabel(""); got != "dev" {
			t.Fatalf("expected dev for empty, got %q", got)
		}
		if got := versionLabel("dev"); got != "dev" {
			t.Fatalf("expected dev to stay, got %q", got)
		}
		if got := versionLabel("1.2.3"); got != "v1.2.3" {
			t.Fatalf("expected v prefix, got %q", got)
		}
		if got := versionLabel("v2.0.0"); got != "v2.0.0" {
			t.Fatalf("expected existing prefix to remain, got %q", got)
		}
	})

	t.Run("compressMiddle keeps both ends visible", func(t *testing.T) {
		got := compressMiddle("donut-eclipse-foundation-garlic", 18)
		if !strings.HasPrefix(got, "don") {
			t.Fatalf("expected head to remain visible, got %q", got)
		}
		if !strings.Contains(got, "...") {
			t.Fatalf("expected ellipsis, got %q", got)
		}
		if !strings.HasSuffix(got, "rlic") {
			t.Fatalf("expected tail to remain visible, got %q", got)
		}
	})

	t.Run("compressMiddle never exceeds width", func(t *testing.T) {
		txt := "donut-eclipse-foundation-garlic"
		for width := 1; width <= 8; width++ {
			got := compressMiddle(txt, width)
			if displayWidth(got) > width {
				t.Fatalf("width=%d produced %q with display width %d", width, got, displayWidth(got))
			}
		}
	})

	t.Run("formatProjectRow keeps leaf and count", func(t *testing.T) {
		item := projectItem{
			project: history.Project{
				Path:     "/alice/bob/cherry/donut-eclipse-foundation-garlic",
				Sessions: []history.Session{{SessionID: "sess-1"}, {SessionID: "sess-2"}},
			},
		}
		got := formatProjectRow(item, 36)
		if !strings.Contains(got, "/donut") {
			t.Fatalf("expected leaf marker to remain visible, got %q", got)
		}
		if !strings.Contains(got, "garlic") {
			t.Fatalf("expected leaf tail to remain visible, got %q", got)
		}
		if !strings.HasSuffix(got, "  (2)") {
			t.Fatalf("expected session count suffix, got %q", got)
		}
		if displayWidth(got) > 36 {
			t.Fatalf("expected width <= 36, got %d for %q", displayWidth(got), got)
		}
	})

	t.Run("formatProjectRow aligns slash column", func(t *testing.T) {
		left := projectItem{
			project: history.Project{
				Path:     "/alice/bob/cherry/donut-eclipse-foundation-garlic",
				Sessions: []history.Session{{SessionID: "sess-1"}},
			},
		}
		right := projectItem{
			project: history.Project{
				Path:     "/tiny/x",
				Sessions: []history.Session{{SessionID: "sess-2"}},
			},
		}

		leftRow := formatProjectRow(left, 36)
		rightRow := formatProjectRow(right, 36)
		if strings.LastIndex(leftRow, "/") != strings.LastIndex(rightRow, "/") {
			t.Fatalf("expected last slash to align, got %q and %q", leftRow, rightRow)
		}
	})

	t.Run("formatProjectRow keeps current prefix visible", func(t *testing.T) {
		item := projectItem{
			project: history.Project{
				Path:     "/alice/bob/cherry/donut-eclipse-foundation-garlic",
				Sessions: []history.Session{{SessionID: "sess-1"}},
			},
			isCurrent: true,
		}
		got := formatProjectRow(item, 32)
		if !strings.HasPrefix(got, "[current] ") {
			t.Fatalf("expected current prefix, got %q", got)
		}
		if !strings.Contains(got, "garlic") {
			t.Fatalf("expected final directory to remain visible, got %q", got)
		}
		if displayWidth(got) > 32 {
			t.Fatalf("expected width <= 32, got %d for %q", displayWidth(got), got)
		}
	})

	t.Run("formatProjectRow preserves width with unknown projects", func(t *testing.T) {
		item := projectItem{
			project: history.Project{Key: "(unknown)"},
		}
		got := formatProjectRow(item, 10)
		if displayWidth(got) > 10 {
			t.Fatalf("expected width <= 10, got %d for %q", displayWidth(got), got)
		}
	})
}

func TestSelectSessionRequiresLoadProjects(t *testing.T) {
	if _, err := SelectSession(context.Background(), Options{}); err == nil {
		t.Fatalf("expected error when LoadProjects is nil")
	}
}

func TestErrorTypesAndUIEvent(t *testing.T) {
	if (UpdateRequested{}).Error() != "update requested" {
		t.Fatalf("unexpected UpdateRequested error")
	}
	if (ProxyToggleRequested{}).Error() != "proxy toggle requested" {
		t.Fatalf("unexpected ProxyToggleRequested error")
	}
	now := time.Now()
	ev := &uiEvent{when: now}
	if ev.When() != now {
		t.Fatalf("expected uiEvent time to match")
	}
}

func TestPreviewTextHelpers(t *testing.T) {
	session := &history.Session{FilePath: "/tmp/session.jsonl"}
	child := &history.ChildSession{FilePath: "/tmp/sub.jsonl"}

	if got := previewFilePath(session, child); got != "/tmp/sub.jsonl" {
		t.Fatalf("expected child file path, got %q", got)
	}
	if got := previewFilePath(session, nil); got != "/tmp/session.jsonl" {
		t.Fatalf("expected session file path, got %q", got)
	}
	if got := previewFilePath(nil, nil); got != "" {
		t.Fatalf("expected empty file path, got %q", got)
	}

	state := newTestState(nil)
	cacheKey := previewCacheKey(session, nil)
	state.previewError[cacheKey] = previewErrorEntry{message: "boom"}
	if got := previewTextForItem(state, session, nil); got != "Preview failed: boom" {
		t.Fatalf("unexpected preview error text: %q", got)
	}
	delete(state.previewError, cacheKey)
	state.previewCache[cacheKey] = previewCacheEntry{text: "hello"}
	if got := previewTextForItem(state, session, nil); got != "hello" {
		t.Fatalf("unexpected preview text: %q", got)
	}
	delete(state.previewCache, cacheKey)
	state.previewLoading[cacheKey] = previewCacheMeta{}
	if got := previewTextForItem(state, session, nil); got != "Loading preview..." {
		t.Fatalf("unexpected preview loading text: %q", got)
	}
	if got := previewTextForItem(state, nil, nil); got != "" {
		t.Fatalf("expected empty preview text, got %q", got)
	}
}

func TestWrappedPreviewLinesCacheReusesWrappedLongPreview(t *testing.T) {
	project := history.Project{Key: "proj-1", Path: "/tmp/proj-1"}
	session := &history.Session{SessionID: "sess-1", FilePath: "/tmp/sess-1.jsonl"}
	state := newTestState([]history.Project{project})
	cacheKey := previewCacheKey(session, nil)
	meta := previewCacheMeta{
		path:          session.FilePath,
		size:          100,
		modTime:       time.Unix(10, 0),
		filterVersion: previewFilterVersion,
		maxMessages:   0,
	}
	state.previewCache[cacheKey] = previewCacheEntry{
		text:     strings.Repeat("long preview ", 200),
		meta:     meta,
		revision: previewMetaRevision(meta),
	}

	first := wrappedPreviewLinesForSelection(state, project, session, nil, false, Options{}, 40)
	second := wrappedPreviewLinesForSelection(state, project, session, nil, false, Options{}, 40)
	if len(first) == 0 || len(second) == 0 {
		t.Fatalf("expected wrapped preview lines")
	}
	if &first[0] != &second[0] {
		t.Fatalf("expected unchanged preview to reuse wrapped line cache")
	}

	meta.size++
	state.previewCache[cacheKey] = previewCacheEntry{
		text:     "fresh preview text",
		meta:     meta,
		revision: previewMetaRevision(meta),
	}
	third := wrappedPreviewLinesForSelection(state, project, session, nil, false, Options{}, 40)
	if len(third) == 0 || &first[0] == &third[0] {
		t.Fatalf("expected changed preview revision to rebuild wrapped lines")
	}
	if !strings.Contains(strings.Join(third, "\n"), "fresh preview text") {
		t.Fatalf("rebuilt preview missing fresh text: %#v", third)
	}
}

func TestWrappedPreviewLinesCacheKeepsRecentSelections(t *testing.T) {
	project := history.Project{Key: "proj-1", Path: "/tmp/proj-1"}
	sessionA := &history.Session{SessionID: "sess-a", FilePath: "/tmp/sess-a.jsonl"}
	sessionB := &history.Session{SessionID: "sess-b", FilePath: "/tmp/sess-b.jsonl"}
	state := newTestState([]history.Project{project})
	metaA := previewCacheMeta{path: sessionA.FilePath, size: 100, modTime: time.Unix(10, 0), filterVersion: previewFilterVersion}
	metaB := previewCacheMeta{path: sessionB.FilePath, size: 100, modTime: time.Unix(11, 0), filterVersion: previewFilterVersion}
	state.previewCache[previewCacheKey(sessionA, nil)] = previewCacheEntry{text: strings.Repeat("a preview ", 200), meta: metaA, revision: previewMetaRevision(metaA)}
	state.previewCache[previewCacheKey(sessionB, nil)] = previewCacheEntry{text: strings.Repeat("b preview ", 200), meta: metaB, revision: previewMetaRevision(metaB)}

	firstA := wrappedPreviewLinesForSelection(state, project, sessionA, nil, false, Options{}, 40)
	firstB := wrappedPreviewLinesForSelection(state, project, sessionB, nil, false, Options{}, 40)
	secondA := wrappedPreviewLinesForSelection(state, project, sessionA, nil, false, Options{}, 40)
	secondB := wrappedPreviewLinesForSelection(state, project, sessionB, nil, false, Options{}, 40)
	if len(firstA) == 0 || len(firstB) == 0 || len(secondA) == 0 || len(secondB) == 0 {
		t.Fatalf("expected wrapped lines for both sessions")
	}
	if &firstA[0] != &secondA[0] {
		t.Fatalf("expected session A wrapped lines to survive switching to B")
	}
	if &firstB[0] != &secondB[0] {
		t.Fatalf("expected session B wrapped lines to survive switching back to A")
	}
}

func TestWrappedPreviewLinesCacheEvictsByBudget(t *testing.T) {
	state := newTestState(nil)
	for i := 0; i < previewLinesCacheMaxEntries+2; i++ {
		entry := previewLinesCacheEntry{
			key:   "key-" + strconv.Itoa(i),
			lines: []string{"line-" + strconv.Itoa(i)},
			cost:  1,
		}
		rememberPreviewLines(state, entry)
	}
	if got := len(state.previewLinesCache); got != previewLinesCacheMaxEntries {
		t.Fatalf("cache entries = %d, want %d", got, previewLinesCacheMaxEntries)
	}
	if _, ok := state.previewLinesCache["key-0"]; ok {
		t.Fatalf("oldest cache entry should be evicted")
	}

	tooLarge := previewLinesCacheEntry{
		key:   "too-large",
		lines: []string{strings.Repeat("x", previewLinesCacheMaxBytes+1)},
		cost:  previewLinesCacheMaxBytes + 1,
	}
	rememberPreviewLines(state, tooLarge)
	if _, ok := state.previewLinesCache["too-large"]; ok {
		t.Fatalf("oversized preview should not be cached")
	}
}

func TestDrawPreviewSearchKeyDoesNotEmbedPreviewText(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	longPreview := strings.Repeat("very-long-preview-text ", 2000)
	project := history.Project{
		Key:  "proj-1",
		Path: "/tmp/proj-1",
		Sessions: []history.Session{{
			SessionID: "sess-1",
			FilePath:  "/tmp/sess-1.jsonl",
		}},
	}
	state := newTestState([]history.Project{project})
	state.focus = "preview"
	state.lastListFocus = "sessions"
	state.sessionState.selected = 1
	cacheKey := previewCacheKey(&project.Sessions[0], nil)
	meta := previewCacheMeta{
		path:          project.Sessions[0].FilePath,
		size:          100,
		modTime:       time.Unix(10, 0),
		filterVersion: previewFilterVersion,
		maxMessages:   0,
	}
	state.previewCache[cacheKey] = previewCacheEntry{
		text:     longPreview,
		meta:     meta,
		revision: previewMetaRevision(meta),
	}

	if err := draw(screen, state, Options{}, make(chan previewEvent, 1)); err != nil {
		t.Fatalf("draw error: %v", err)
	}
	if strings.Contains(state.previewSearchKey, longPreview[:128]) {
		t.Fatalf("preview search key embedded preview text")
	}
	if len(state.previewSearchKey) > 1024 {
		t.Fatalf("preview search key length = %d, want compact key", len(state.previewSearchKey))
	}
}
