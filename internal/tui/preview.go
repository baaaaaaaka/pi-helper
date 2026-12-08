package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

func buildPreviewLines(
	project history.Project,
	session *history.Session,
	child *history.ChildSession,
	selectedIsNew bool,
	state *uiState,
	previewText string,
	opts Options,
) []string {
	if state.loadError != nil && len(state.projects) == 0 {
		return []string{fmt.Sprintf("Load error: %v", state.loadError)}
	}
	if shouldShowLoadingRows(state) {
		return loadingPreviewLines(state)
	}
	if project.Path == "" && len(state.projects) == 0 {
		return []string{"No Pi sessions found.", "Run Pi to create a session first."}
	}

	lines := []string{}
	if project.Path != "" {
		lines = append(lines, "Project:")
		lines = append(lines, "  "+project.Path)
	}
	if selectedIsNew {
		cwd := newSessionCwd(project, opts.DefaultCwd)
		if cwd != "" {
			lines = append(lines, "")
			lines = append(lines, "Start a new Pi session in:")
			lines = append(lines, "  "+cwd)
		} else {
			lines = append(lines, "")
			lines = append(lines, "Start a new Pi session in the current directory.")
		}
		return lines
	}
	if session == nil {
		lines = append(lines, "")
		lines = append(lines, "Select a session to preview.")
		return lines
	}

	return appendSessionPreview(lines, session, child, previewText)
}

func appendSessionPreview(lines []string, session *history.Session, child *history.ChildSession, text string) []string {
	if child != nil {
		opened := child.AsSession(session.ProjectPath)
		lines = append(lines, "", "Fork:", "  ID: "+opened.SessionID, "  Parent: "+session.SessionID)
		session = &opened
	} else {
		lines = append(lines, "", "Session:", "  ID: "+session.SessionID)
		if session.Summary != "" {
			lines = append(lines, "  Summary: "+session.Summary)
		}
	}
	if session.FirstPrompt != "" {
		lines = append(lines, "  First prompt: "+session.FirstPrompt)
	}
	if session.MessageCount > 0 {
		lines = append(lines, fmt.Sprintf("  Messages: %d", session.MessageCount))
	}
	if len(session.Children) > 0 {
		lines = append(lines, fmt.Sprintf("  Forks: %d", len(session.Children)))
	}
	if !session.CreatedAt.IsZero() {
		lines = append(lines, "  Created: "+session.CreatedAt.Format(time.RFC3339))
	}
	if !session.ModifiedAt.IsZero() {
		lines = append(lines, "  Modified: "+session.ModifiedAt.Format(time.RFC3339))
	}
	if text != "" {
		lines = append(lines, "", "Preview:", text)
	}
	return lines
}

func renderProjectRows(items []projectItem, focused bool, state listState, viewW, viewH int) []row {
	rows := make([]row, 0, min(len(items), viewH))
	start := clamp(state.scroll, 0, max(0, len(items)))
	end := min(len(items), start+max(0, viewH))
	for i := start; i < end; i++ {
		rows = append(rows, row{
			label: formatProjectRow(items[i], viewW),
			bold:  items[i].isCurrent,
		})
	}
	return applySelection(rows, focused, listState{selected: state.selected - start})
}

func renderSessionRows(items []sessionItem, focused bool, state listState, viewH int) []row {
	rows := make([]row, 0, min(len(items), viewH))
	start := clamp(state.scroll, 0, max(0, len(items)))
	end := min(len(items), start+max(0, viewH))
	for i := start; i < end; i++ {
		item := items[i]
		rowItem := row{label: item.label, identity: item.identity(), sessionRow: item.kind != sessionItemNew}
		if item.kind == sessionItemChildSession {
			rowItem.dim = true
		}
		rows = append(rows, rowItem)
	}
	return applySelection(rows, focused, listState{selected: state.selected - start})
}

func loadingRows(state *uiState, viewH int) []row {
	if viewH <= 0 {
		return nil
	}
	rows := []row{{
		label: loadingPrimaryText(state),
		bold:  true,
		dim:   true,
	}}
	if viewH > 1 {
		rows = append(rows, row{
			label: loadingSecondaryText(),
			dim:   true,
		})
	}
	if viewH > 2 {
		rows = append(rows, row{
			label: loadingElapsedText(state),
			dim:   true,
		})
	}
	return rows
}

func shouldShowLoadingRows(state *uiState) bool {
	return state.loadingProjects && len(state.projects) == 0
}

func loadingPrimaryText(state *uiState) string {
	return fmt.Sprintf("%s Loading Pi session history...", loadingFrame(state))
}

func loadingSecondaryText() string {
	return "Large histories can take a while."
}

func loadingElapsedText(state *uiState) string {
	return "Elapsed: " + formatLoadingElapsed(loadingElapsed(state))
}

func loadingPreviewLines(state *uiState) []string {
	return []string{
		loadingPrimaryText(state),
		loadingSecondaryText(),
		loadingElapsedText(state),
	}
}

func loadingStatusText(state *uiState) string {
	return loadingPrimaryText(state) + "  " + loadingElapsedText(state)
}

func loadingFrame(state *uiState) string {
	loadingFrames := [...]string{"-", "\\", "|", "/"}
	if len(loadingFrames) == 0 {
		return "-"
	}
	elapsed := loadingElapsed(state)
	frame := int(elapsed / (125 * time.Millisecond))
	return loadingFrames[frame%len(loadingFrames)]
}

func loadingElapsed(state *uiState) time.Duration {
	if state == nil || state.loadingStartedAt.IsZero() {
		return 0
	}
	now := time.Now
	if state.now != nil {
		now = state.now
	}
	return maxDuration(0, now().Sub(state.loadingStartedAt))
}

func formatLoadingElapsed(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%ds", int(d.Round(time.Second)/time.Second))
}

func maxDuration(a time.Duration, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

type row struct {
	identity   session.SessionID
	sessionRow bool
	mark       Mark
	ascii      bool
	label      string
	dim        bool
	bold       bool
	selected   bool
	focused    bool
}

func previewCacheKey(session *history.Session, child *history.ChildSession) string {
	if child != nil {
		if path := strings.TrimSpace(child.FilePath); path != "" {
			return "child:" + path + "\x00" + child.SessionID
		}
		if id := strings.TrimSpace(child.SessionID); id != "" {
			return "child:" + id
		}
	}
	if session != nil {
		if sessionID := strings.TrimSpace(session.SessionID); sessionID != "" {
			return "session:" + sessionIdentityKey(*session)
		}
		if path := strings.TrimSpace(session.FilePath); path != "" {
			return "session:" + path
		}
	}
	return ""
}

func previewFilePath(session *history.Session, child *history.ChildSession) string {
	if child != nil {
		return strings.TrimSpace(child.FilePath)
	}
	if session != nil {
		return strings.TrimSpace(session.FilePath)
	}
	return ""
}

func previewTextForItem(state *uiState, session *history.Session, child *history.ChildSession) string {
	cacheKey := previewCacheKey(session, child)
	if cacheKey == "" {
		return ""
	}
	if errEntry, ok := state.previewError[cacheKey]; ok && errEntry.message != "" {
		if entry, hasPreview := state.previewCache[cacheKey]; hasPreview && entry.text != "" {
			return entry.text + "\n\nPreview refresh failed: " + errEntry.message
		}
		return "Preview failed: " + errEntry.message
	}
	if entry, ok := state.previewCache[cacheKey]; ok && entry.text != "" {
		if _, loading := state.previewLoading[cacheKey]; loading {
			return entry.text + "\n\nRefreshing preview..."
		}
		return entry.text
	}
	if _, ok := state.previewLoading[cacheKey]; ok {
		return "Loading preview..."
	}
	return ""
}

func wrappedPreviewLinesForSelection(
	state *uiState,
	project history.Project,
	session *history.Session,
	child *history.ChildSession,
	selectedIsNew bool,
	opts Options,
	width int,
) []string {
	if state == nil {
		return nil
	}
	if state.workers != nil {
		return state.asyncPreviewLines(project, session, child, selectedIsNew, opts, width)
	}
	key := previewLinesCacheKey(state, project, session, child, selectedIsNew, opts, width)
	if key != "" && state.previewLines.key == key {
		return state.previewLines.lines
	}
	if key != "" {
		if cached, ok := state.previewLinesCache[key]; ok {
			state.previewLines = cached
			touchPreviewLinesCache(state, key)
			return cached.lines
		}
	}
	previewText := previewTextForItem(state, session, child)
	lines := buildPreviewLines(project, session, child, selectedIsNew, state, previewText, opts)
	wrapped := buildWrappedLines(lines, width)
	entry := previewLinesCacheEntry{key: key, lines: wrapped, cost: previewLinesCost(wrapped)}
	state.previewLines = entry
	rememberPreviewLines(state, entry)
	return wrapped
}

func rememberPreviewLines(state *uiState, entry previewLinesCacheEntry) {
	if state == nil || entry.key == "" || entry.cost <= 0 || entry.cost > previewLinesCacheMaxBytes-state.previewCacheBytes {
		return
	}
	if state.previewLinesCache == nil {
		state.previewLinesCache = map[string]previewLinesCacheEntry{}
	}
	if old, ok := state.previewLinesCache[entry.key]; ok {
		state.previewLinesBytes -= old.cost
		removePreviewLinesCacheOrder(state, entry.key)
	}
	state.previewLinesCache[entry.key] = entry
	state.previewLinesOrder = append(state.previewLinesOrder, entry.key)
	state.previewLinesBytes += entry.cost
	state.trimPreviewLines()
}

func (state *uiState) trimPreviewLines() {
	budget := previewLinesCacheMaxBytes - state.previewCacheBytes
	for (len(state.previewLinesOrder) > previewLinesCacheMaxEntries || state.previewLinesBytes > budget) && len(state.previewLinesOrder) > 0 {
		evictKey := state.previewLinesOrder[0]
		state.previewLinesOrder = state.previewLinesOrder[1:]
		evicted, ok := state.previewLinesCache[evictKey]
		if !ok {
			continue
		}
		delete(state.previewLinesCache, evictKey)
		state.previewLinesBytes -= evicted.cost
	}
}

func touchPreviewLinesCache(state *uiState, key string) {
	if state == nil || key == "" {
		return
	}
	removePreviewLinesCacheOrder(state, key)
	state.previewLinesOrder = append(state.previewLinesOrder, key)
}

func removePreviewLinesCacheOrder(state *uiState, key string) {
	if state == nil || key == "" || len(state.previewLinesOrder) == 0 {
		return
	}
	for i, existing := range state.previewLinesOrder {
		if existing == key {
			copy(state.previewLinesOrder[i:], state.previewLinesOrder[i+1:])
			state.previewLinesOrder = state.previewLinesOrder[:len(state.previewLinesOrder)-1]
			return
		}
	}
}

func previewLinesCost(lines []string) int {
	cost := 0
	for _, line := range lines {
		cost += len(line)
	}
	return cost
}

func previewLinesCacheKey(
	state *uiState,
	project history.Project,
	session *history.Session,
	child *history.ChildSession,
	selectedIsNew bool,
	opts Options,
	width int,
) string {
	if state == nil {
		return ""
	}
	parts := []string{
		fmt.Sprintf("w:%d", width),
		fmt.Sprintf("loading:%t:%d", shouldShowLoadingRows(state), state.loadingStartedAt.UnixNano()),
		"loaderr:" + errorString(state.loadError),
		"project:" + strings.TrimSpace(project.Key),
		"path:" + strings.TrimSpace(project.Path),
		fmt.Sprintf("new:%t", selectedIsNew),
		"default:" + strings.TrimSpace(opts.DefaultCwd),
		"preview:" + previewContentRevision(state, session, child),
	}
	if shouldShowLoadingRows(state) {
		parts = append(parts, fmt.Sprintf("loadingTick:%d", loadingElapsed(state)/(125*time.Millisecond)))
	}
	if session != nil {
		parts = append(parts,
			"sid:"+strings.TrimSpace(session.SessionID),
			"summary:"+strings.TrimSpace(session.Summary),
			"first:"+strings.TrimSpace(session.FirstPrompt),
			fmt.Sprintf("messages:%d", session.MessageCount),
			fmt.Sprintf("forks:%d", len(session.Children)),
			fmt.Sprintf("created:%d", session.CreatedAt.UnixNano()),
			fmt.Sprintf("modified:%d", session.ModifiedAt.UnixNano()),
		)
	}
	if child != nil {
		parts = append(parts,

			"parent:"+strings.TrimSpace(child.ParentSessionID),
			"subfirst:"+strings.TrimSpace(child.FirstPrompt),
			fmt.Sprintf("submessages:%d", child.MessageCount),
			fmt.Sprintf("subcreated:%d", child.CreatedAt.UnixNano()),
			fmt.Sprintf("submodified:%d", child.ModifiedAt.UnixNano()),
		)
	}
	return strings.Join(parts, "\x00")
}

func previewContentRevision(state *uiState, session *history.Session, child *history.ChildSession) string {
	cacheKey := previewCacheKey(session, child)
	if cacheKey == "" {
		return "none"
	}
	if errEntry, ok := state.previewError[cacheKey]; ok && errEntry.message != "" {
		if entry, hasPreview := state.previewCache[cacheKey]; hasPreview {
			revision := "ok:" + previewCacheEntryRevision(entry)
			return revision + ":refreshErr:" + previewMetaRevision(errEntry.meta) + ":" + errEntry.message
		}
		return "err:" + previewMetaRevision(errEntry.meta) + ":" + errEntry.message
	}
	if entry, ok := state.previewCache[cacheKey]; ok {
		revision := "ok:" + previewCacheEntryRevision(entry)
		if loadingMeta, ok := state.previewLoading[cacheKey]; ok {
			revision += ":refreshing:" + previewMetaRevision(loadingMeta)
		}
		return revision
	}
	if loadingMeta, ok := state.previewLoading[cacheKey]; ok {
		return "loading:" + previewMetaRevision(loadingMeta)
	}
	return "empty"
}

func previewCacheEntryRevision(entry previewCacheEntry) string {
	if entry.revision != "" {
		return entry.revision
	}
	if entry.meta.path != "" {
		return previewMetaRevision(entry.meta)
	}
	return previewTextFallbackRevision(entry.text)
}

func previewMetaRevision(meta previewCacheMeta) string {
	return strings.Join([]string{
		strings.TrimSpace(meta.path),
		strconv.FormatInt(meta.size, 10),
		strconv.FormatInt(meta.modTime.UnixNano(), 10),
		strings.TrimSpace(meta.filterVersion),
		strconv.Itoa(meta.maxMessages),
	}, ":")
}

func previewTextFallbackRevision(text string) string {
	if text == "" {
		return "empty"
	}
	const edge = 64
	if len(text) <= edge*2 {
		return fmt.Sprintf("text:%d:%s", len(text), text)
	}
	return fmt.Sprintf("text:%d:%s:%s", len(text), text[:edge], text[len(text)-edge:])
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func applySelection(rows []row, focused bool, state listState) []row {
	if len(rows) == 0 {
		return rows
	}
	state.clamp(len(rows))
	rows[state.selected].selected = true
	rows[state.selected].focused = focused
	rows[state.selected].dim = false
	return rows
}

func filterProjects(items []projectItem, needle string) []projectItem {
	return filterList(context.Background(), listQuery[projectItem]{items: items, needle: needle})
}

func (i projectItem) searchText() (string, string, bool) {
	return i.label, i.searchLabel, i.alwaysVisible
}

func previewFindMatches(lines []string, needle string) []int {
	n := strings.ToLower(strings.TrimSpace(needle))
	if n == "" {
		return nil
	}
	out := make([]int, 0, len(lines))
	for i, ln := range lines {
		if strings.Contains(strings.ToLower(ln), n) {
			out = append(out, i)
		}
	}
	return out
}

func previewScrollToMatch(matchLine int, viewH int) int {
	vh := max(1, viewH)
	return max(0, matchLine-(vh/2))
}

func isPreviewNavKey(ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd:
		return true
	}
	return false
}

func filterSessions(items []sessionItem, needle string) []sessionItem {
	return filterList(context.Background(), listQuery[sessionItem]{items: items, needle: needle})
}

func (i sessionItem) searchText() (string, string, bool) {
	return i.label, i.searchLabel, i.alwaysVisible
}

func applyListNavigation(state *listState, nItems int, viewH int, ev *tcell.EventKey) {
	if nItems <= 0 {
		state.selected = 0
		state.scroll = 0
		return
	}
	switch ev.Key() {
	case tcell.KeyUp:
		state.selected = clamp(state.selected-1, 0, nItems-1)
	case tcell.KeyDown:
		state.selected = clamp(state.selected+1, 0, nItems-1)
	case tcell.KeyPgUp:
		state.selected = clamp(state.selected-max(1, viewH), 0, nItems-1)
	case tcell.KeyPgDn:
		state.selected = clamp(state.selected+max(1, viewH), 0, nItems-1)
	case tcell.KeyHome:
		state.selected = 0
	case tcell.KeyEnd:
		state.selected = nItems - 1
	case tcell.KeyRune:
		switch ev.Rune() {
		case 'k', 'K':
			state.selected = clamp(state.selected-1, 0, nItems-1)
		case 'j', 'J':
			state.selected = clamp(state.selected+1, 0, nItems-1)
		case 'g':
			state.selected = 0
		case 'G':
			state.selected = nItems - 1
		default:
			return
		}
	default:
		return
	}
	state.ensureVisible(viewH, nItems)
}

func applyPreviewNavigation(state *previewState, nLines int, viewH int, ev *tcell.EventKey) {
	if nLines <= 0 || viewH <= 0 {
		state.scroll = 0
		return
	}
	switch ev.Key() {
	case tcell.KeyUp:
		state.scroll = clamp(state.scroll-1, 0, max(0, nLines-viewH))
	case tcell.KeyDown:
		state.scroll = clamp(state.scroll+1, 0, max(0, nLines-viewH))
	case tcell.KeyPgUp:
		state.scroll = clamp(state.scroll-max(1, viewH), 0, max(0, nLines-viewH))
	case tcell.KeyPgDn:
		state.scroll = clamp(state.scroll+max(1, viewH), 0, max(0, nLines-viewH))
	case tcell.KeyHome:
		state.scroll = 0
	case tcell.KeyEnd:
		state.scroll = max(0, nLines-viewH)
	}
}

func (s *listState) clamp(nItems int) {
	if nItems <= 0 {
		s.selected = 0
		s.scroll = 0
		return
	}
	s.selected = clamp(s.selected, 0, nItems-1)
	s.scroll = clamp(s.scroll, 0, max(0, nItems-1))
}

func (s *listState) ensureVisible(viewH int, nItems int) {
	if nItems <= 0 || viewH <= 0 {
		s.scroll = 0
		return
	}
	maxScroll := max(0, nItems-viewH)
	if s.selected < s.scroll {
		s.scroll = s.selected
	} else if s.selected >= s.scroll+viewH {
		s.scroll = s.selected - viewH + 1
	}
	s.scroll = clamp(s.scroll, 0, maxScroll)
}
