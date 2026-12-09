package tui

import (
	"context"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

const maxSearchBytes = 4096

func handleKey(ctx context.Context, screen tcell.Screen, state *uiState, opts Options, ev *tcell.EventKey) (*Selection, error) {
	if state.inputMode != "" {
		searchInput(state, ev)
		return nil, nil
	}
	switch key := navigationKey(ev); key {
	case tcell.KeyCtrlU:
		if state.updateStatus != nil && state.updateStatus.Supported && state.updateStatus.UpdateAvailable {
			return nil, UpdateRequested{}
		}
	case tcell.KeyCtrlK:
		return nil, SkillsRequested{}
	case tcell.KeyCtrlP:
		if state.proxyPending {
			return nil, nil
		}
		return nil, ProxyToggleRequested{Enable: !state.proxyEnabled, RequireConfig: !state.proxyEnabled && !state.proxyConfigured}
	case tcell.KeyCtrlR:
		if !state.loadingProjects {
			refreshState(ctx, state, opts)
		}
	case tcell.KeyCtrlC, tcell.KeyEscape:
		return nil, errQuit
	case tcell.KeyTab, tcell.KeyLeft, tcell.KeyRight:
		state.moveFocus(key)
	case tcell.KeyRune:
		return handleRune(screen, state, opts, ev)
	default:
		return handleListKey(screen, state, opts, ev, key), nil
	}
	return nil, nil
}

func searchInput(state *uiState, ev *tcell.EventKey) {
	switch ev.Key() {
	case tcell.KeyESC:
		if state.inputMode == "preview" {
			state.previewSearchBuf = state.previewSearch
		}
		state.inputMode = ""
		state.inputBuffer = ""
		return
	case tcell.KeyEnter:
		state.applySearch()
		state.inputMode = ""
		state.inputBuffer = ""
		return
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if len(state.inputBuffer) > 0 {
			state.inputBuffer = state.inputBuffer[:len(state.inputBuffer)-1]
		}
		if state.inputMode == "preview" && len(state.previewSearchBuf) > 0 {
			state.previewSearchBuf = state.previewSearchBuf[:len(state.previewSearchBuf)-1]
		}
		return
	case tcell.KeyRune:
		ch := ev.Rune()
		if ch >= 32 && ch <= 126 && len(state.inputBuffer) < maxSearchBytes {
			state.inputBuffer += string(ch)
			if state.inputMode == "preview" {
				state.previewSearchBuf += string(ch)
			}
		}
		return
	default:
		return
	}
}

func (s *uiState) applySearch() {
	switch s.inputMode {
	case "projects":
		s.projectFilter = strings.TrimSpace(s.inputBuffer)
	case "sessions":
		s.sessionFilter = strings.TrimSpace(s.inputBuffer)
	case "preview":
		s.previewSearch = strings.TrimSpace(s.previewSearchBuf)
		s.previewSearchBuf = s.previewSearch
		s.previewMatchIdx = 0
		s.previewSearchKey = ""
	}
}

func navigationKey(ev *tcell.EventKey) tcell.Key {
	switch ev.Key() {
	case tcell.KeyCtrlJ, tcell.KeyCtrlM:
		return tcell.KeyEnter
	case tcell.KeyRune:
		switch ev.Rune() {
		case 'q', 'Q':
			return tcell.KeyEscape
		case 'r', 'R':
			return tcell.KeyCtrlR
		case 'h', 'H':
			return tcell.KeyLeft
		case 'l', 'L':
			return tcell.KeyRight
		case '\n', '\r':
			return tcell.KeyEnter
		}
	}
	return ev.Key()
}

func (s *uiState) moveFocus(key tcell.Key) {
	target := "projects"
	switch {
	case key == tcell.KeyLeft && s.focus == "preview":
		target = s.lastListFocus
	case key != tcell.KeyLeft && s.focus == "projects":
		target = "sessions"
	case key != tcell.KeyLeft && s.focus == "sessions":
		target = "preview"
	case key == tcell.KeyRight && s.focus == "preview":
		target = s.lastListFocus
	}
	s.focus = target
	if target != "preview" {
		s.lastListFocus = target
	}
}

func handleRune(screen tcell.Screen, s *uiState, opts Options, ev *tcell.EventKey) (*Selection, error) {
	switch ev.Rune() {
	case '?':
		s.showLegend = !s.showLegend
		s.legendScroll = 0
	case '/':
		s.beginSearch()
	case 'n', 'N':
		if s.focus == "preview" && len(s.previewMatches) > 0 {
			step := -1
			if ev.Rune() == 'n' {
				step = 1
			}
			n := len(s.previewMatches)
			s.previewMatchIdx = (s.previewMatchIdx + step + n) % n
			layout := computeLayout(screen, max(1, s.statusHeight))
			s.previewState.scroll = previewScrollToMatch(s.previewMatches[s.previewMatchIdx], max(0, layout.preview.h-2))
		}
	default:
		return handleListKey(screen, s, opts, ev, tcell.KeyRune), nil
	}
	return nil, nil
}

func (s *uiState) beginSearch() {
	s.inputMode = s.focus
	switch s.focus {
	case "projects":
		s.inputBuffer = s.projectFilter
	case "sessions":
		s.inputBuffer = s.sessionFilter
	case "preview":
		s.previewSearchBuf = s.previewSearch
	}
}

func handleListKey(screen tcell.Screen, s *uiState, opts Options, ev *tcell.EventKey, key tcell.Key) *Selection {
	layout := computeLayout(screen, max(1, s.statusHeight))
	if s.showLegend && isPreviewNavKey(ev) {
		state := previewState{scroll: s.legendScroll}
		applyPreviewNavigation(&state, len(markHelpLines(markHelpArea(screen, layout).w-2, !supportsMarks(screen, opts.Monochrome))), max(0, markHelpArea(screen, layout).h-2), ev)
		s.legendScroll = state.scroll
		return nil
	}
	focus := s.listFocus(layout)
	projects := s.projectItems(opts)
	s.projectState.clamp(len(projects))
	project := selectedProject(projects, s.projectState.selected)
	sessions := s.sessionItems(project)
	s.sessionState.clamp(len(sessions))
	item, ok := selectedSessionItem(sessions, s.sessionState.selected)
	switch {
	case key == tcell.KeyCtrlO:
		if focus == "sessions" && ok {
			s.toggleChildren(project, item, layout.sessions.h-2)
		}
	case key == tcell.KeyCtrlN:
		return s.newSessionSelection(project, opts)
	case key == tcell.KeyEnter:
		if !shouldShowLoadingRows(s) {
			return s.openSelection(project, item, opts)
		}
	case key == tcell.KeyRune && (ev.Rune() == 'f' || ev.Rune() == 'F'):
		if focus == "sessions" && item.kind == sessionItemMain {
			return s.pickSession(project, item.session, SelectionActionFork, SelectionRowKindMain)
		}
	default:
		s.navigateLists(ev, opts, layout, project, item, len(projects), len(sessions))
	}
	return nil
}

func (s *uiState) listFocus(layout layout) string {
	if layout.mode == "1col" && s.focus == "preview" {
		return s.lastListFocus
	}
	return s.focus
}

func (s *uiState) toggleChildren(project history.Project, item sessionItem, height int) {
	parentID := sessionItemParentID(item)
	if parentID == "" {
		return
	}
	if s.expandedSessions[parentID] {
		delete(s.expandedSessions, parentID)
	} else {
		s.expandedSessions[parentID] = true
	}
	s.expansionRevision++
	items := s.sessionItems(project)
	s.sessionState.clamp(len(items))
	if idx := findSessionIndex(items, parentID); idx >= 0 {
		s.sessionState.selected = idx
		s.sessionState.ensureVisible(height, len(items))
	}
}

func (s *uiState) newSessionSelection(p history.Project, opts Options) *Selection {
	if cwd := newSessionCwd(p, opts.DefaultCwd); cwd != "" {
		return &Selection{Project: p, Cwd: cwd, UseProxy: s.proxyEnabled}
	}
	return nil
}

func (s *uiState) openSelection(p history.Project, item sessionItem, opts Options) *Selection {
	switch item.kind {
	case sessionItemNew:
		return s.newSessionSelection(p, opts)
	case sessionItemMain:
		return s.pickSession(p, item.session, SelectionActionOpen, SelectionRowKindMain)
	case sessionItemChildSession:
		return s.pickSession(p, item.child.AsSession(p.Path), SelectionActionOpen, SelectionRowKindChildSession)
	}
	return nil
}

func (s *uiState) pickSession(project history.Project, session history.Session, action SelectionAction, row SelectionRowKind) *Selection {
	return &Selection{Action: action, RowKind: row, SourceSession: session.Identity(), Project: project, Session: session, UseProxy: s.proxyEnabled}
}

func (s *uiState) navigateLists(ev *tcell.EventKey, opts Options, mode layout, p history.Project, item sessionItem, projects, sessions int) {
	focus := s.listFocus(mode)
	if s.focus == "preview" && isPreviewNavKey(ev) {
		focus = "preview"
	}
	switch focus {
	case "projects":
		prev := s.projectState.selected
		applyListNavigation(&s.projectState, projects, mode.projects.h-2, ev)
		if s.projectState.selected != prev {
			s.sessionState = listState{}
			s.previewState.scroll = 0
		}
	case "sessions":
		prev := s.sessionState.selected
		applyListNavigation(&s.sessionState, sessions, mode.sessions.h-2, ev)
		if s.sessionState.selected != prev {
			s.previewState.scroll = 0
		}
	case "preview":
		session, child, isNew := sessionSelection(item)
		lines := wrappedPreviewLinesForSelection(s, p, session, child, isNew, opts, max(0, mode.preview.w-2))
		if !s.layoutPending {
			applyPreviewNavigation(&s.previewState, len(lines), max(0, mode.preview.h-2), ev)
		}
	}
}

func refreshState(ctx context.Context, state *uiState, opts Options) {
	if state.workers != nil {
		state.workers.requestRefresh(false)
		return
	}
	projects, err := opts.LoadProjects(ctx)
	if err != nil {
		state.loadError = err
		return
	}
	state.loadError = nil
	state.projects = projects
	state.projectRevision++
	state.projectState = listState{}
	state.sessionState = listState{}
	state.previewState = previewState{}
	state.currentSelection = selectionIdentity{}
	state.pendingSelection = selectionIdentity{}
}

func refreshStatePreserveSelection(ctx context.Context, state *uiState, opts Options) {
	if state.workers != nil {
		state.workers.requestRefresh(true)
		return
	}
	selection := state.currentSelection
	projects, err := opts.LoadProjects(ctx)
	if err != nil {
		state.loadError = err
		return
	}
	state.loadError = nil
	state.projects = projects
	state.projectRevision++
	state.pendingSelection = selection
}
