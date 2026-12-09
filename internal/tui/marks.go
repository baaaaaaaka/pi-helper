package tui

import (
	"context"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/gdamore/tcell/v2"
)

const statusInterval = time.Second

type Mark uint8

const (
	Unmarked Mark = iota
	TeamsRunning
	LocalRunning
	WaitingForAnswer
	TeamsIdle
)

type SessionActivity struct {
	Running, WaitingForAnswer bool
	StartedByTeams            bool
	Unknown                   bool
}

type ProxyStatus struct {
	Enabled, Configured bool
}

// LoadStatus supplies the local and Teams snapshots as one observation.
type StatusSnapshots struct {
	Local, Teams     map[session.SessionID]SessionActivity
	LocalUnavailable bool
	Proxy            *ProxyStatus
}

type statusResult struct {
	marks    map[session.SessionID]Mark
	snapshot StatusSnapshots
	err      error
}

func mergeStatus(v StatusSnapshots) map[session.SessionID]Mark {
	marks := make(map[session.SessionID]Mark, len(v.Local)+len(v.Teams))
	for id, state := range v.Local {
		switch {
		case state.WaitingForAnswer:
			marks[id] = WaitingForAnswer
		case state.Running && state.StartedByTeams:
			marks[id] = TeamsRunning
		case state.Running:
			marks[id] = LocalRunning
		}
	}
	for id, state := range v.Teams {
		switch {
		case state.WaitingForAnswer || marks[id] == WaitingForAnswer:
			marks[id] = WaitingForAnswer
		case state.Running:
			marks[id] = TeamsRunning
		case marks[id] == Unmarked:
			marks[id] = TeamsIdle
		}
	}
	return marks
}

type statusWorker struct {
	*latestWorker[struct{}, statusResult]
	changed chan struct{}
	started time.Time
}

func startStatus(ctx context.Context, opts Options) *statusWorker {
	if opts.LoadStatus == nil {
		return nil
	}
	changed := make(chan struct{}, 1)
	wake := func(context.Context) {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	worker := newLatestWorker(ctx, wake, func(ctx context.Context, _ struct{}) statusResult {
		v, err := opts.LoadStatus(ctx)
		return statusResult{marks: mergeStatus(v), snapshot: v, err: err}
	})
	started := opts.now()
	worker.submit(struct{}{})
	return &statusWorker{latestWorker: worker, changed: changed, started: started}
}

func (s *selector) watchStatus(ctx context.Context, changed <-chan struct{}) {
	timer := time.NewTicker(statusInterval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-changed:
			postUIEvent(ctx, s.done, s.screen, &uiEvent{kind: "status"})
		case <-timer.C:
			postUIEvent(ctx, s.done, s.screen, &uiEvent{kind: "status-tick"})
		}
	}
}

func (s *uiState) requestStatusAt(w *latestWorker[struct{}, statusResult], now time.Time) {
	if w == nil || s.statusPending {
		return
	}
	if !s.statusRequestedAt.IsZero() && now.Sub(s.statusRequestedAt) < statusInterval {
		return
	}
	s.statusRequestedAt = now
	s.statusPending = true
	w.submit(struct{}{})
}

func (s *uiState) applyStatus(opts Options, w *latestWorker[struct{}, statusResult]) {
	if w == nil {
		return
	}
	result, ok := w.take()
	if !ok {
		return
	}
	s.statusPending = false
	s.marks = keepUnobservedMarks(s.marks, result)
	if proxy := result.snapshot.Proxy; proxy != nil {
		s.proxyEnabled, s.proxyConfigured, s.proxyPending = proxy.Enabled, proxy.Configured, false
	}
	if result.err != nil && opts.Report != nil {
		opts.Report(result.err)
	}
}

func keepUnobservedMarks(previous map[session.SessionID]Mark, result statusResult) map[session.SessionID]Mark {
	marks := result.marks
	for id, state := range marks {
		if state == TeamsIdle && localMarkUnknown(result.snapshot, id) {
			delete(marks, id)
		}
	}
	for id, state := range previous {
		if activeMark(state) && localMarkUnknown(result.snapshot, id) && !activeMark(marks[id]) {
			marks[id] = state
		}
	}
	return marks
}

func localMarkUnknown(snapshot StatusSnapshots, id session.SessionID) bool {
	local, ok := snapshot.Local[id]
	return local.Unknown || (!ok && snapshot.LocalUnavailable)
}

func activeMark(mark Mark) bool {
	return mark == TeamsRunning || mark == LocalRunning || mark == WaitingForAnswer
}

func (i sessionItem) identity() session.SessionID {
	if i.kind == sessionItemChildSession {
		return session.SessionID{Path: i.child.FilePath, HeaderID: i.child.SessionID}
	}
	return i.session.Identity()
}

func decorateRows(rows []row, marks map[session.SessionID]Mark, ascii bool) {
	for i := range rows {
		rows[i].mark = marks[rows[i].identity]
		rows[i].ascii = ascii
	}
}

func supportsMarks(screen tcell.Screen, monochrome bool) bool {
	return !monochrome && screen.Colors() > 0 && screen.CanDisplay('●', false) && screen.CanDisplay('○', false)
}

func drawMark(screen tcell.Screen, x, y int, mark Mark, ascii bool, style tcell.Style) {
	symbol := ' '
	color := tcell.ColorDefault
	switch mark {
	case TeamsRunning:
		symbol, color = markSymbol(ascii, 'T', '●'), tcell.ColorGreen
	case LocalRunning:
		symbol, color = markSymbol(ascii, 'R', '●'), tcell.ColorBlue
	case WaitingForAnswer:
		symbol, color = markSymbol(ascii, '?', '●'), tcell.ColorYellow
	case TeamsIdle:
		symbol, color = markSymbol(ascii, 'I', '○'), tcell.ColorGray
	}
	if !ascii && color != tcell.ColorDefault {
		_, bg, _ := style.Decompose()
		style = style.Reverse(false).Background(bg).Foreground(color)
	}
	screen.SetContent(x, y, symbol, nil, style)
}

func markSymbol(ascii bool, letter, symbol rune) rune {
	if ascii {
		return letter
	}
	return symbol
}

func drawMarkLegend(screen tcell.Screen, ascii bool) {
	w, h := screen.Size()
	if w <= 0 || h <= 0 {
		return
	}
	labels := [...]string{" Teams ", " Local ", " Ask ", " Idle "}
	if w < 32 {
		labels = [...]string{"T ", "L ", "Q ", "I "}
	}
	if w < 18 {
		labels = [...]string{" ", " ", " ", " "}
	}
	x := 0
	for i, mark := range [...]Mark{TeamsRunning, LocalRunning, WaitingForAnswer, TeamsIdle} {
		if x >= w {
			return
		}
		drawMark(screen, x, h-1, mark, ascii, tcell.StyleDefault)
		label := truncate(labels[i], w-x-1)
		writeText(screen, x+1, h-1, label, tcell.StyleDefault)
		x += 1 + displayWidth(label)
	}
	writeText(screen, x, h-1, truncate("[?] Help", w-x), tcell.StyleDefault)
}

func markHelpLines(width int, ascii bool) []string {
	if ascii {
		return buildWrappedLines([]string{
			"T  Running from Teams",
			"R  Running locally or in the background",
			"?  Waiting for an answer or a dialog response",
			"I  Linked to Teams, idle",
			"? to close",
		}, width)
	}
	return buildWrappedLines([]string{
		"T / green ●  Running from Teams",
		"R / blue ●  Running locally or in the background",
		"? / yellow ●  Waiting for an answer or a dialog response",
		"I / gray ○  Linked to Teams, idle",
		"? to close",
	}, width)
}

func fitStatus(lines []statusLine, height int) []statusLine {
	limit := min(len(lines), max(0, height-5))
	return lines[len(lines)-limit:]
}

func markHelpArea(screen tcell.Screen, mode layout) rect {
	if mode.mode == "1col" {
		width, height := screen.Size()
		return rect{w: width, h: height - 1}
	}
	return mode.preview
}

func drawMarkHelp(screen tcell.Screen, mode layout, ascii bool, scroll int) {
	area := markHelpArea(screen, mode)
	drawBox(screen, area, "Session status", true, "")
	drawPreview(screen, area, markHelpLines(area.w-2, ascii), scroll, nil)
}
