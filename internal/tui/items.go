package tui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/mattn/go-runewidth"
)

func buildProjectItems(projects []history.Project, defaultCwd string) []projectItem {
	orderedProjects := append([]history.Project(nil), projects...)
	sort.SliceStable(orderedProjects, func(i, j int) bool {
		return projectLess(orderedProjects[i], orderedProjects[j])
	})

	items := make([]projectItem, 0, len(orderedProjects)+1)
	currentPath := strings.TrimSpace(defaultCwd)
	currentResolved := normalizePathForCompare(currentPath)
	currentIdx := -1

	for _, project := range orderedProjects {
		label := projectSearchLabel(project)
		isCurrent := currentResolved != "" && isSamePath(project.Path, currentResolved)
		items = append(items, projectItem{
			label:         label,
			project:       project,
			isCurrent:     isCurrent,
			alwaysVisible: isCurrent,
		})
		if isCurrent {
			currentIdx = len(items) - 1
		}
	}

	if currentResolved != "" {
		if currentIdx == -1 {
			project := history.Project{Path: currentPath}
			items = append([]projectItem{{
				label:         projectSearchLabel(project),
				project:       project,
				isCurrent:     true,
				alwaysVisible: true,
			}}, items...)
		} else if currentIdx != 0 {
			cur := items[currentIdx]
			items = append([]projectItem{cur}, append(items[:currentIdx], items[currentIdx+1:]...)...)
		}
	}

	return items
}

func buildSessionItems(project history.Project, expanded map[string]bool) []sessionItem {
	items := []sessionItem{{
		label:         "(New Session)",
		kind:          sessionItemNew,
		alwaysVisible: true,
	}}
	for _, session := range project.Sessions {
		items = appendSessionItem(items, session, sessionItem{kind: sessionItemMain, session: session}, expanded, 0)
	}
	return items
}

func appendSessionItem(items []sessionItem, s history.Session, item sessionItem, expanded map[string]bool, depth int) []sessionItem {
	ts := "unknown"
	if !s.ModifiedAt.IsZero() {
		ts = s.ModifiedAt.Format("2006-01-02 15:04")
	}
	isExpanded := expanded[sessionIdentityKey(s)]
	marker := "   "
	if len(s.Children) > 0 && depth < history.MaxForkDepth {
		marker = "[+]"
		if isExpanded {
			marker = "[-]"
		}
	}
	title := s.DisplayTitle()
	if item.kind == sessionItemChildSession {
		item.label = strings.Repeat("  ", depth) + "|- fork " + title + "  (" + ts + ")"
		if len(s.Children) > 0 {
			item.label = strings.Repeat("  ", depth) + marker + " fork " + title + "  (" + ts + ")"
		}
	} else {
		item.label = marker + " " + title + "  (" + ts + ")"
	}
	items = append(items, item)
	if isExpanded && depth < history.MaxForkDepth {
		for _, child := range s.Children {
			next := sessionItem{kind: sessionItemChildSession, child: child, parentSession: s}
			items = appendSessionItem(items, child.AsSession(s.ProjectPath), next, expanded, depth+1)
		}
	}
	return items
}

func projectSearchLabel(project history.Project) string {
	label := strings.TrimSpace(project.Path)
	if label == "" {
		label = strings.TrimSpace(project.Key)
	}
	if label == "" {
		label = "Unknown project"
	}
	return label
}

func projectLess(left, right history.Project) bool {
	leftTime := projectModifiedAt(left)
	rightTime := projectModifiedAt(right)
	switch {
	case leftTime.IsZero() && !rightTime.IsZero():
		return false
	case !leftTime.IsZero() && rightTime.IsZero():
		return true
	case !leftTime.Equal(rightTime):
		return leftTime.After(rightTime)
	}
	return projectSortKey(left) < projectSortKey(right)
}

func projectModifiedAt(project history.Project) time.Time {
	var latest time.Time
	for _, session := range project.Sessions {
		if session.ModifiedAt.After(latest) {
			latest = session.ModifiedAt
		}
		for _, child := range session.Children {
			if child.ModifiedAt.After(latest) {
				latest = child.ModifiedAt
			}
		}
	}
	return latest
}

func projectSortKey(project history.Project) string {
	key := strings.TrimSpace(project.Path)
	if key == "" {
		key = strings.TrimSpace(project.Key)
	}
	return strings.ToLower(key)
}

func formatProjectRow(item projectItem, width int) string {
	if width <= 0 {
		return ""
	}

	prefix := ""
	if item.isCurrent {
		prefix = "[current] "
	}

	suffix := ""
	if count := len(item.project.Sessions); count > 0 {
		suffix = fmt.Sprintf("  (%d)", count)
	}

	bodyWidth := width - displayWidth(prefix) - displayWidth(suffix)
	if bodyWidth <= 0 {
		return truncate(prefix+suffix, width)
	}

	body := formatProjectPath(item.project, bodyWidth)
	row := prefix + body + suffix
	if displayWidth(row) > width {
		return truncate(row, width)
	}
	return row
}

func formatProjectPath(project history.Project, width int) string {
	if width <= 0 {
		return ""
	}

	path := strings.TrimSpace(project.Path)
	if path == "" {
		return padRight(compressMiddle(projectSearchLabel(project), width), width)
	}

	parent, leaf, ok := splitProjectPath(path)
	if !ok {
		return padRight(compressMiddle(path, width), width)
	}
	if parent == "" {
		return padRight(compressLeaf(leaf, width), width)
	}

	slashWidth := displayWidth("/")
	if width <= slashWidth+1 {
		return padRight(compressLeaf(leaf, width), width)
	}

	parentAreaWidth := min(6, max(2, width/4))
	leafAreaWidth := width - slashWidth - parentAreaWidth
	if leafAreaWidth < 1 {
		return padRight(compressLeaf(leaf, width), width)
	}

	parentDisplay := fitParentForSlash(parent, parentAreaWidth)
	leafDisplay := compressLeaf(leaf, leafAreaWidth)
	body := padLeft(parentDisplay, parentAreaWidth) + "/" + padRight(leafDisplay, leafAreaWidth)
	if displayWidth(body) > width {
		return padRight(truncate(body, width), width)
	}
	return body
}

func splitProjectPath(path string) (parent, leaf string, ok bool) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", "", false
	}

	cut := strings.LastIndexAny(trimmed, `/\`)
	if cut < 0 {
		return "", trimmed, true
	}

	leaf = strings.Trim(trimmed[cut+1:], `/\`)
	parent = strings.Trim(trimmed[:cut], `/\`)
	if leaf == "" {
		leaf = strings.Trim(trimmed, `/\`)
		parent = ""
	}
	if leaf == "" {
		return "", "", false
	}
	return parent, leaf, true
}

func compressMiddle(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(s) <= width {
		return s
	}
	if width <= displayWidth("...") {
		return truncate(s, width)
	}

	remaining := width - displayWidth("...")
	headWidth := 0
	tailWidth := 0
	switch {
	case remaining == 1:
		headWidth = 1
	case remaining == 2:
		headWidth = 1
		tailWidth = 1
	default:
		tailWidth = max(1, min(remaining-1, (remaining*3)/5))
		headWidth = remaining - tailWidth
	}

	head := headByDisplayWidth(s, headWidth)
	tail := tailByDisplayWidth(s, tailWidth)
	if head == "" && tail == "" {
		return truncate(s, width)
	}
	if tail == "" {
		return head + "..."
	}
	if head == "" {
		return "..." + tail
	}
	return head + "..." + tail
}

func compressLeaf(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(s) <= width {
		return s
	}

	token := trailingToken(s)
	if token != "" && token != s {
		tokenWidth := displayWidth(token)
		ellipsisWidth := displayWidth("...")
		if tokenWidth+ellipsisWidth < width {
			headWidth := width - ellipsisWidth - tokenWidth
			head := headByDisplayWidth(s, headWidth)
			if head != "" {
				return head + "..." + token
			}
		}
	}

	return compressMiddle(s, width)
}

func headByDisplayWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	var buf strings.Builder
	curWidth := 0
	for _, ch := range s {
		chWidth := runewidth.RuneWidth(ch)
		if chWidth == 0 {
			buf.WriteRune(ch)
			continue
		}
		if curWidth+chWidth > width {
			break
		}
		buf.WriteRune(ch)
		curWidth += chWidth
	}
	return buf.String()
}

func tailByDisplayWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(s)
	start := len(runes)
	curWidth := 0
	for start > 0 {
		ch := runes[start-1]
		chWidth := runewidth.RuneWidth(ch)
		if chWidth == 0 {
			start--
			continue
		}
		if curWidth+chWidth > width {
			break
		}
		start--
		curWidth += chWidth
	}
	return string(runes[start:])
}

func fitParentForSlash(parent string, width int) string {
	if width <= 0 {
		return ""
	}
	parent = strings.TrimSpace(parent)
	if parent == "" {
		return ""
	}
	if displayWidth(parent) <= width {
		return parent
	}
	if width <= 2 {
		return truncate(parent, width)
	}
	return ".." + tailByDisplayWidth(parent, width-2)
}

func trailingToken(s string) string {
	if s == "" {
		return ""
	}
	cut := strings.LastIndexAny(s, "-_. ")
	if cut < 0 || cut == len(s)-1 {
		return ""
	}
	return s[cut+1:]
}

func padLeft(s string, width int) string {
	curWidth := displayWidth(s)
	if curWidth >= width {
		return s
	}
	return strings.Repeat(" ", width-curWidth) + s
}

func selectedProject(items []projectItem, idx int) history.Project {
	if idx < 0 || idx >= len(items) {
		return history.Project{}
	}
	return items[idx].project
}

func selectedSessionItem(items []sessionItem, idx int) (sessionItem, bool) {
	if idx < 0 || idx >= len(items) {
		return sessionItem{}, false
	}
	return items[idx], true
}

func resolveSelectionForDraw(state *uiState, projects []projectItem) (history.Project, []sessionItem, sessionItem, bool) {
	pending := state.pendingSelection
	state.pendingSelection = selectionIdentity{}
	projectRestored := false
	if pending.project != (projectSelectionIdentity{}) {
		if projectIdx := findProjectSelectionIndex(projects, pending.project); projectIdx >= 0 {
			state.projectState.selected = projectIdx
			projectRestored = true
		}
	}
	state.projectState.clamp(len(projects))
	project := selectedProject(projects, state.projectState.selected)

	sessions := state.sessionItems(project)
	if projectRestored && pending.session.kind != "" {
		if sessionIdx := findSessionSelectionIndex(sessions, pending.session); sessionIdx >= 0 {
			state.sessionState.selected = sessionIdx
		}
	}
	state.sessionState.clamp(len(sessions))
	item, ok := selectedSessionItem(sessions, state.sessionState.selected)

	state.currentSelection = selectionIdentity{project: projectIdentity(project)}
	if ok {
		state.currentSelection.session = sessionItemSelectionIdentity(item)
	}
	return project, sessions, item, ok
}

func projectIdentity(project history.Project) projectSelectionIdentity {
	if path := strings.TrimSpace(project.Path); path != "" {
		return projectSelectionIdentity{path: path}
	}
	if key := strings.TrimSpace(project.Key); key != "" {
		return projectSelectionIdentity{key: key}
	}
	return projectSelectionIdentity{}
}

func sessionItemSelectionIdentity(item sessionItem) sessionSelectionIdentity {
	switch item.kind {
	case sessionItemNew:
		return sessionSelectionIdentity{kind: sessionItemNew}
	case sessionItemMain:
		itemIdentity := sessionObjectIdentity(item.session)
		if itemIdentity == (sessionObjectSelectionIdentity{}) {
			return sessionSelectionIdentity{}
		}
		return sessionSelectionIdentity{kind: sessionItemMain, item: itemIdentity}
	case sessionItemChildSession:
		itemIdentity := childObjectIdentity(item.child)
		if itemIdentity == (sessionObjectSelectionIdentity{}) {
			return sessionSelectionIdentity{}
		}
		return sessionSelectionIdentity{
			kind:   sessionItemChildSession,
			parent: sessionObjectIdentity(item.parentSession),
			item:   itemIdentity,
		}
	default:
		return sessionSelectionIdentity{}
	}
}

func sessionObjectIdentity(s history.Session) sessionObjectSelectionIdentity {
	return sessionObjectSelectionIdentity{sessionID: s.SessionID, filePath: s.FilePath}
}

func sessionIdentityKey(s history.Session) string {
	id := sessionObjectIdentity(s)
	if id.filePath == "" {
		return id.sessionID
	}
	return id.filePath + "\x00" + id.sessionID
}

func childObjectIdentity(child history.ChildSession) sessionObjectSelectionIdentity {
	return sessionObjectIdentity(history.Session(child))
}

func findProjectSelectionIndex(items []projectItem, identity projectSelectionIdentity) int {
	for i, item := range items {
		if projectIdentity(item.project) == identity {
			return i
		}
	}
	return -1
}

func findSessionSelectionIndex(items []sessionItem, identity sessionSelectionIdentity) int {
	for i, item := range items {
		if sessionItemSelectionIdentity(item) == identity {
			return i
		}
	}
	return -1
}

func sessionSelection(item sessionItem) (*history.Session, *history.ChildSession, bool) {
	switch item.kind {
	case sessionItemNew:
		return nil, nil, true
	case sessionItemChildSession:
		return &item.parentSession, &item.child, false
	case sessionItemMain:
		return &item.session, nil, false
	default:
		return nil, nil, false
	}
}

func sessionItemParentID(item sessionItem) string {
	switch item.kind {
	case sessionItemChildSession:
		if len(item.child.Children) > 0 {
			return sessionIdentityKey(item.child.AsSession(item.parentSession.ProjectPath))
		}
		return sessionIdentityKey(item.parentSession)
	case sessionItemMain:
		return sessionIdentityKey(item.session)
	default:
		return ""
	}
}

func findSessionIndex(items []sessionItem, sessionID string) int {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return -1
	}
	for i, item := range items {
		if item.kind == sessionItemMain && sessionIdentityKey(item.session) == sessionID {
			return i
		}
		if item.kind == sessionItemChildSession && sessionIdentityKey(item.child.AsSession("")) == sessionID {
			return i
		}
	}
	return -1
}

func normalizePathForCompare(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func isSamePath(path string, currentResolved string) bool {
	if strings.TrimSpace(path) == "" || currentResolved == "" {
		return false
	}
	return normalizePathForCompare(path) == currentResolved
}

func newSessionCwd(project history.Project, defaultCwd string) string {
	if strings.TrimSpace(project.Path) != "" {
		return strings.TrimSpace(project.Path)
	}
	if strings.TrimSpace(defaultCwd) != "" {
		return strings.TrimSpace(defaultCwd)
	}
	return ""
}
