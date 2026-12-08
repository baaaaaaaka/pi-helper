package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func computeLayout(screen tcell.Screen, statusHeight int) layout {
	maxX, maxY := screen.Size()
	if statusHeight <= 0 {
		statusHeight = 1
	}
	if maxY > 0 {
		statusHeight = clamp(statusHeight, 1, maxY)
	}
	usableH := max(1, maxY-statusHeight)

	if maxX >= 120 && usableH >= 10 {
		leftW := min(40, max(24, maxX/4))
		midW := min(60, max(32, maxX/3))
		rightW := max(20, maxX-leftW-midW)
		return layout{
			projects: rect{y: 0, x: 0, h: usableH, w: leftW},
			sessions: rect{y: 0, x: leftW, h: usableH, w: midW},
			preview:  rect{y: 0, x: leftW + midW, h: usableH, w: rightW},
			mode:     "3col",
		}
	}

	if maxX >= 80 && usableH >= 10 {
		leftW := min(40, max(24, maxX/3))
		rightW := maxX - leftW
		convH := max(6, int(float64(usableH)*0.6))
		prevH := max(3, usableH-convH)
		return layout{
			projects: rect{y: 0, x: 0, h: usableH, w: leftW},
			sessions: rect{y: 0, x: leftW, h: convH, w: rightW},
			preview:  rect{y: convH, x: leftW, h: prevH, w: rightW},
			mode:     "2col",
		}
	}

	listH := max(1, int(float64(usableH)*0.6))
	if usableH > 1 {
		listH = clamp(listH, 1, usableH-1)
	}
	return layout{
		projects: rect{y: 0, x: 0, h: listH, w: maxX},
		sessions: rect{y: 0, x: 0, h: listH, w: maxX},
		preview:  rect{y: listH, x: 0, h: usableH - listH, w: maxX},
		mode:     "1col",
	}
}

func draw(screen tcell.Screen, state *uiState, opts Options, previewCh chan<- previewEvent) error {
	screen.Clear()
	ascii := !supportsMarks(screen, opts.Monochrome)
	projects := state.projectItems(opts)
	project, sessions, item, _ := resolveSelectionForDraw(state, projects)
	selected, child, isNew := sessionSelection(item)
	if selected != nil || child != nil {
		ensurePreview(screen, state, opts, selected, child, previewCh)
	} else if state.workers != nil {
		state.selectPreviewRead("")
	}
	maxX, maxY := screen.Size()
	showFailure := state.showUpdateFailure(opts.now())
	left := state.statusText(newSessionCwd(project, opts.DefaultCwd), isNew, showFailure)
	right, bold := state.updateLabel(opts.Version, showFailure)
	statusLines := fitStatus(buildStatusLines(maxX, left, right, bold), maxY)
	state.statusHeight = len(statusLines) + 1
	mode := computeLayout(screen, state.statusHeight)
	state.drawLists(screen, mode, projects, sessions, ascii)
	if !state.showLegend {
		lines := wrappedPreviewLinesForSelection(state, project, selected, child, isNew, opts, max(0, mode.preview.w-2))
		state.drawPreview(screen, mode, lines)
	}
	drawStatusLinesAt(screen, statusLines, 1)
	if state.showLegend {
		drawMarkHelp(screen, mode, ascii, state.legendScroll)
	}
	drawMarkLegend(screen, ascii)
	screen.Show()
	return nil
}

func (s *uiState) statusText(cwd string, isNew, showFailure bool) []statusSegment {
	proxy := "Proxy mode (Ctrl+P): off"
	if s.proxyEnabled {
		proxy = "Proxy mode (Ctrl+P): on"
	}
	open := "Enter: open"
	newHint := ""
	if cwd != "" {
		newHint = "  Ctrl+N: new"
		if isNew {
			open = "Enter: new"
		}
	}
	hints := s.statusHints(cwd, open, newHint, proxy, showFailure)
	style := tcell.StyleDefault.Reverse(true)
	segments := []statusSegment{{text: hints, style: style}}
	if s.loadingProjects && len(s.projects) > 0 {
		segments = append(segments, statusSegment{text: "  Indexing remaining history…", style: style})
	}
	return segments
}

func (s *uiState) statusHints(cwd, open, newHint, proxy string, showFailure bool) string {
	const quit = "  q: quit"
	switch {
	case s.loadError != nil && len(s.projects) == 0 && cwd != "":
		return "No history found. " + open + "  " + proxy + quit
	case s.loadError != nil:
		return fmt.Sprintf("Load error: %v", s.loadError)
	case showFailure && s.inputMode == "":
		return "Update check failed: " + s.updateStatus.Error
	case shouldShowLoadingRows(s):
		return loadingStatusText(s) + "  " + proxy + quit
	case s.searchingLists():
		return "Searching history..."
	case s.inputMode != "":
		return "Type to search. Enter: apply  Esc: cancel  " + proxy
	case s.focus == "preview":
		hint := "Up/Down PgUp/PgDn Home/End: scroll  /: search  Ctrl+O: forks  " +
			open + "  f: fork  Tab/Left/Right: switch" + newHint + "  " + proxy + quit
		if s.previewSearch != "" && len(s.previewMatches) > 0 {
			hint += "  n/N: next/prev"
		}
		return hint
	default:
		return "Tab/Left/Right: switch  /: search  Ctrl+O: forks  " + open + "  f: fork  r: refresh" + newHint + "  " + proxy + quit
	}
}

func (s *uiState) showUpdateFailure(now time.Time) bool {
	return s.updateStatus != nil && !s.updateStatus.Supported && s.updateStatus.Error != "" && now.Before(s.updateErrorUntil)
}

func (s *uiState) updateLabel(version string, showError bool) (string, bool) {
	label := versionLabel(version)
	switch {
	case s.updateStatus == nil:
		return label, false
	case s.updateStatus.Supported && s.updateStatus.UpdateAvailable:
		return label + "  Ctrl+U upgrade", true
	case s.updateStatus.Supported:
		return label + " latest", false
	case showError:
		return label + " update failed", true
	default:
		return label, false
	}
}

func (s *uiState) drawLists(screen tcell.Screen, mode layout, projects []projectItem, sessions []sessionItem, ascii bool) {
	s.projectState.ensureVisible(mode.projects.h-2, len(projects))
	s.sessionState.ensureVisible(mode.sessions.h-2, len(sessions))
	focus := s.listFocus(mode)
	if mode.mode != "1col" || focus != "sessions" {
		rows := renderProjectRows(projects, focus == "projects", s.projectState, mode.projects.w-2, max(0, mode.projects.h-2))
		s.drawList(screen, mode.projects, "Projects", focus == "projects", s.projectFilter, rows)
	}
	if mode.mode != "1col" || focus == "sessions" {
		rows := renderSessionRows(sessions, focus == "sessions", s.sessionState, max(0, mode.sessions.h-2))
		decorateRows(rows, s.marks, ascii)
		s.drawList(screen, mode.sessions, "Sessions", focus == "sessions", s.sessionFilter, rows)
	}
}

func (s *uiState) drawList(screen tcell.Screen, box rect, title string, focused bool, filter string, rows []row) {
	if strings.EqualFold(title, s.inputMode) {
		filter = s.inputBuffer
	}
	if shouldShowLoadingRows(s) {
		rows = loadingRows(s, box.h-2)
	}
	drawBox(screen, box, title, focused, filter)
	drawList(screen, box, rows)
}

func (state *uiState) drawPreview(screen tcell.Screen, mode layout, lines []string) {
	filter := state.previewSearch
	if state.inputMode == "preview" {
		filter = state.previewSearchBuf
	}
	drawBox(screen, mode.preview, "Preview", state.focus == "preview", filter)
	viewH := max(0, mode.preview.h-2)
	if !state.layoutPending {
		state.previewState.scroll = clamp(state.previewState.scroll, 0, max(0, len(lines)-viewH))
	}
	state.matchSynchronousPreview(lines, viewH)
	var lineAttrs map[int]tcell.Style
	if len(state.previewMatches) > 0 {
		matchLine := state.previewMatches[state.previewMatchIdx]
		lineAttrs = map[int]tcell.Style{matchLine: tcell.StyleDefault.Reverse(true)}
	}
	scroll := state.previewState.scroll
	if state.layoutPending {
		scroll = 0
	}
	drawPreview(screen, mode.preview, lines, scroll, lineAttrs)
}

func (s *uiState) matchSynchronousPreview(lines []string, height int) {
	key := s.previewLines.key + "|search:" + s.previewSearch
	if s.workers != nil || key == s.previewSearchKey {
		return
	}
	s.previewSearchKey = key
	s.previewMatches = nil
	s.previewMatchIdx = 0
	if s.previewSearch != "" {
		s.previewMatches = previewFindMatches(lines, s.previewSearch)
		if len(s.previewMatches) > 0 {
			s.previewState.scroll = previewScrollToMatch(s.previewMatches[0], height)
		}
	}
}

func ensurePreview(
	screen tcell.Screen,
	state *uiState,
	opts Options,
	session *history.Session,
	child *history.ChildSession,
	previewCh chan<- previewEvent,
) {
	cacheKey := previewCacheKey(session, child)
	filePath := previewFilePath(session, child)
	if cacheKey == "" || filePath == "" {
		if state.workers != nil {
			state.selectPreviewRead("")
		}
		return
	}
	if state.workers != nil {
		state.selectPreviewRead(cacheKey)
	}
	meta, err := sessionPreviewMeta(opts, session, child)
	if err != nil {
		state.previewError[cacheKey] = previewErrorEntry{message: err.Error(), meta: meta}
		state.forgetPreview(cacheKey)
		delete(state.previewLoading, cacheKey)
		return
	}
	if entry, ok := state.previewCache[cacheKey]; ok && entry.meta.equal(meta) {
		state.touchPreview(cacheKey)
		return
	}
	if errEntry, ok := state.previewError[cacheKey]; ok && errEntry.meta.equal(meta) {
		return
	}
	if loadingMeta, ok := state.previewLoading[cacheKey]; ok {
		if loadingMeta.equal(meta) {
			return
		}
		delete(state.previewError, cacheKey)
	}
	delete(state.previewError, cacheKey)
	state.previewLoading[cacheKey] = meta

	if state.workers != nil {
		state.workers.read.submit(previewReadJob{key: cacheKey, meta: meta})
		return
	}
	go func(key string, path string, meta previewCacheMeta) {
		text, err := history.ReadSessionPreviewText(context.Background(), path, meta.maxMessages, 0)
		previewCh <- previewEvent{cacheKey: key, meta: meta, text: text, err: err}
		screen.PostEvent(&uiEvent{when: time.Now(), kind: "preview"})
	}(cacheKey, filePath, meta)
}

func sessionPreviewMeta(opts Options, selected *history.Session, child *history.ChildSession) (previewCacheMeta, error) {
	if child != nil {
		opened := child.AsSession("")
		selected = &opened
	}
	if opts.ReadPreview != nil {
		return previewCacheMeta{path: selected.FilePath, headerID: selected.SessionID,
			modTime: selected.ModifiedAt, size: selected.FileSize, maxMessages: opts.PreviewMessages,
			filterVersion: previewFilterVersion}, nil
	}
	meta, err := previewCacheMetaFor(selected.FilePath, opts.PreviewMessages)
	meta.headerID = selected.SessionID
	return meta, err
}

func previewCacheMetaFor(filePath string, maxMessages int) (previewCacheMeta, error) {
	meta := previewCacheMeta{
		path:          strings.TrimSpace(filePath),
		filterVersion: previewFilterVersion,
		maxMessages:   maxMessages,
	}
	info, err := os.Stat(meta.path)
	if err != nil {
		return meta, err
	}
	meta.size = info.Size()
	meta.modTime = info.ModTime()
	return meta, nil
}

func applyPreviewEvent(state *uiState, ev previewEvent) {
	if state == nil || ev.cacheKey == "" {
		return
	}
	loadingMeta, ok := state.previewLoading[ev.cacheKey]
	if !ok || !loadingMeta.equal(ev.meta) {
		return
	}
	delete(state.previewLoading, ev.cacheKey)
	if ev.err != nil {
		state.previewError[ev.cacheKey] = previewErrorEntry{message: ev.err.Error(), meta: ev.meta}
		return
	}
	revision := previewMetaRevision(ev.meta)
	if old, ok := state.previewCache[ev.cacheKey]; ok && old.text == ev.text {
		revision = previewCacheEntryRevision(old)
	}
	state.rememberPreview(ev.cacheKey, previewCacheEntry{text: ev.text, meta: ev.meta, revision: revision})
	delete(state.previewError, ev.cacheKey)
}
