package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/gdamore/tcell/v2"
)

type monochromeScreen struct{ tcell.Screen }

func (monochromeScreen) Colors() int { return 0 }

func TestStatusMarksOnNarrowScreen(t *testing.T) {
	for _, ascii := range []bool{false, true} {
		t.Run(fmt.Sprint(ascii), func(t *testing.T) {
			screen := newTestScreen(t, 35, 24)
			if ascii {
				screen = monochromeScreen{screen}
			}
			project := history.Project{Path: "/workspace"}
			for i := range 4 {
				project.Sessions = append(project.Sessions, history.Session{SessionID: fmt.Sprint(i), FirstPrompt: "session title", FilePath: fmt.Sprintf("/pi/%d.jsonl", i)})
			}
			state := newTestState([]history.Project{project})
			state.focus = "sessions"
			state.marks = map[session.SessionID]Mark{}
			for i, s := range project.Sessions {
				state.marks[s.Identity()] = Mark(i + 1)
			}
			opts := Options{}
			if err := draw(screen, state, opts, make(chan previewEvent, 1)); err != nil {
				t.Fatal(err)
			}
			assertMarkCells(t, screen, ascii)
			if _, err := handleKey(t.Context(), screen, state, opts, tcell.NewEventKey(tcell.KeyRune, '?', 0)); err != nil {
				t.Fatal(err)
			}
			if err := draw(screen, state, opts, make(chan previewEvent, 1)); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(readScreenLine(screen, 0), "Session status") {
				t.Fatalf("help title missing: %q", readScreenLine(screen, 0))
			}
			if !strings.Contains(readScreenLine(screen, 23), "[?]") {
				t.Fatal("legend hidden behind the help")
			}
		})
	}
}

func assertMarkCells(t *testing.T, screen tcell.Screen, ascii bool) {
	t.Helper()
	symbols := []rune("●●●○")
	colors := []tcell.Color{tcell.ColorGreen, tcell.ColorBlue, tcell.ColorYellow, tcell.ColorGray}
	if ascii {
		symbols = []rune("TR?I")
		colors = []tcell.Color{tcell.ColorDefault, tcell.ColorDefault, tcell.ColorDefault, tcell.ColorDefault}
	}
	for i, symbol := range symbols {
		got, _, style, width := screen.GetContent(1, i+2)
		fg, _, _ := style.Decompose()
		if got != symbol || fg != colors[i] || width != 1 {
			t.Fatalf("row %d: got %q color=%v width=%d, want %q color=%v width=1", i, got, fg, width, symbol, colors[i])
		}
	}
	if !strings.Contains(readScreenLine(screen, 2), "session title") {
		t.Fatal("mark overwrote the title")
	}
}

func TestStatusSnapshotRateAndPrecedence(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := session.SessionID{Path: "project-a/daily", HeaderID: "daily"}
	b := session.SessionID{Path: "project-b/daily", HeaderID: "daily"}
	c := session.SessionID{Path: "project-c/daily", HeaderID: "daily"}
	snapshot := StatusSnapshots{
		Local: map[session.SessionID]SessionActivity{a: {Running: true}, b: {WaitingForAnswer: true}},
		Teams: map[session.SessionID]SessionActivity{a: {}, b: {Running: true}, c: {Running: true}},
	}
	published := make(chan struct{}, 1)
	w := newLatestWorker(ctx, func(context.Context) { published <- struct{}{} }, func(context.Context, struct{}) statusResult {
		return statusResult{marks: mergeStatus(snapshot)}
	})
	s := &uiState{}
	start := time.Unix(10, 0)
	s.requestStatusAt(w, start)
	<-published
	s.applyStatus(Options{}, w)
	if s.marks[a] != LocalRunning || s.marks[b] != WaitingForAnswer || s.marks[c] != TeamsRunning {
		t.Fatalf("marks = %v", s.marks)
	}
	s.requestStatusAt(w, start.Add(statusInterval-time.Nanosecond))
	if s.statusPending {
		t.Fatal("refreshed before one second")
	}
	s.requestStatusAt(w, start.Add(statusInterval))
	<-published
	s.applyStatus(Options{}, w)
	if s.statusPending {
		t.Fatal("refresh at one second did not settle")
	}
}

func TestUnavailableLocalStatusPreservesActiveTeamsMark(t *testing.T) {
	id := session.SessionID{Path: "project/session.jsonl", HeaderID: "session"}
	published := make(chan struct{}, 1)
	w := newLatestWorker(t.Context(), func(context.Context) { published <- struct{}{} }, func(context.Context, struct{}) statusResult {
		return statusResult{
			marks:    mergeStatus(StatusSnapshots{Teams: map[session.SessionID]SessionActivity{id: {}}}),
			snapshot: StatusSnapshots{LocalUnavailable: true},
			err:      context.DeadlineExceeded,
		}
	})
	s := &uiState{marks: map[session.SessionID]Mark{id: WaitingForAnswer}}
	w.submit(struct{}{})
	<-published
	s.applyStatus(Options{}, w)
	if s.marks[id] != WaitingForAnswer {
		t.Fatalf("lost active Teams mark after failed local probe: %v", s.marks[id])
	}
}

func TestHistoryOpensSkillsAndReturnsToPicker(t *testing.T) {
	dir := t.TempDir()
	catalog, err := history.NewCatalog(history.Config{Root: dir, CachePath: filepath.Join(dir, "cache.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	screen := tcell.NewSimulationScreen("")
	opened, pages := 0, 0
	stop := errors.New("returned to picker")
	loaded := make(chan struct{})
	opts := Options{
		Screen: screen,
		LoadProjects: func(ctx context.Context) ([]history.Project, error) {
			defer close(loaded)
			return catalog.Refresh(ctx)
		},
		OnReady: func() error {
			// The picker can exit before the catalog releases its SQLite files.
			t.Cleanup(func() { <-loaded })
			return screen.PostEvent(tcell.NewEventKey(tcell.KeyCtrlK, 0, 0))
		},
	}
	_, err = selectHistory(t.Context(), func(context.Context) error {
		opened++
		return nil
	}, func() (*Selection, error) {
		pages++
		if pages == 2 {
			return nil, stop
		}
		return selectHistoryPage(t.Context(), catalog, opts)
	})
	if !errors.Is(err, stop) || opened != 1 {
		t.Fatalf("skills requested but picker did not resume: opened %d, error %v", opened, err)
	}
}

func TestFirstFrameUsesReadyStatusAndNeverWaitsForStatus(t *testing.T) {
	for _, mode := range []string{"ready", "pending"} {
		t.Run(mode, func(t *testing.T) {
			testFirstFrameStatus(t, mode)
		})
	}
}

func testFirstFrameStatus(t *testing.T, mode string) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	screen := tcell.NewSimulationScreen("UTF-8")
	title := history.Session{SessionID: "daily", FilePath: "/work/daily.jsonl", FirstPrompt: "Q4 active title"}
	finished := errors.New("first frame shown")
	opts := Options{
		Screen: screen, Monochrome: true, DefaultCwd: "/work",
		InitialProjects: []history.Project{{Path: "/work", Sessions: []history.Session{title}}},
		LoadProjects:    func(context.Context) ([]history.Project, error) { return nil, nil },
		LoadStatus: func(ctx context.Context) (StatusSnapshots, error) {
			if mode == "pending" {
				<-ctx.Done()
			}
			return StatusSnapshots{Local: map[session.SessionID]SessionActivity{
				title.Identity(): {Running: true, StartedByTeams: true},
			}}, nil
		},
		OnReady: func() error {
			found := false
			width, height := screen.Size()
			for y := 0; y < height && width > 0; y++ {
				line := readScreenLine(screen, y)
				if strings.Contains(line, "Q4 active title") {
					found = true
					if marked := strings.Contains(line, "T    Q4 active title"); marked != (mode == "ready") {
						t.Errorf("first frame for %s status: %q", mode, line)
					}
				}
			}
			if !found {
				t.Error("first frame did not contain the cached session")
			}
			return finished
		},
	}
	status := startStatus(ctx, opts)
	if mode == "ready" {
		<-status.changed
	}
	if _, err := selectSession(ctx, opts, status); !errors.Is(err, finished) {
		t.Fatalf("first frame: %v", err)
	}
}

func TestAttachChecksSelectedPiIdentity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daily.jsonl")
	if err := os.WriteFile(path, []byte("{\"type\":\"session\",\"id\":\"daily\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	pick := &Selection{Action: SelectionActionOpen, Session: history.Session{FilePath: path, SessionID: "daily", ProjectPath: dir}}
	var output bytes.Buffer
	wantSize := attach.Size{Columns: 86, Rows: 24}
	passed := errors.New("reached M11 host attachment")
	connect := AttachOptions{Output: &output, Open: func(_ context.Context, id session.SessionID, cwd string, size attach.Size) (attach.Link, error) {
		if id != pick.Session.Identity() || cwd != dir || size != wantSize {
			t.Fatalf("attachment got %v %q %v", id, cwd, size)
		}
		return nil, passed
	}}
	run := func(ctx context.Context, open func(context.Context, attach.Size) (attach.Link, error)) (attach.Reason, error) {
		_, err := open(ctx, wantSize)
		return "", err
	}
	if _, err := attachSelection(t.Context(), pick, connect, run); !errors.Is(err, passed) {
		t.Fatalf("attach returned %v", err)
	}
	if !strings.Contains(output.String(), "Starting/attaching Pi...") {
		t.Fatal("missing attachment message")
	}
	if err := os.WriteFile(path, []byte("{\"type\":\"session\",\"id\":\"different\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := attachSelection(t.Context(), pick, connect, run); err == nil || errors.Is(err, passed) {
		t.Fatalf("opened a stale session identity: %v", err)
	}
}

func TestDrawFitsShortTerminal(t *testing.T) {
	screen := newTestScreen(t, 12, 3)
	s := newTestState(nil)
	if err := draw(screen, s, Options{Monochrome: true}, nil); err != nil {
		t.Fatal(err)
	}
	if got := readScreenLine(screen, 2); !strings.Contains(got, "T R ? I") {
		t.Fatalf("legend missing in short terminal: %q", got)
	}
}

func TestSearchSettlesInBackground(t *testing.T) {
	project := history.Project{Path: "/project", Sessions: []history.Session{
		{SessionID: "one", FirstPrompt: "alpha"},
		{SessionID: "two", FirstPrompt: "beta"},
	}}
	state, _ := asyncState(t, []history.Project{project})
	state.sessionFilter = "beta"
	_ = state.sessionItems(project)
	w := state.workers.sessionFilter.worker
	if state.workers.sessionFilter.pending {
		value := waitWorker(t, w)
		w.results <- workerResult[[]sessionItem]{id: w.sequence, value: value}
	}
	rows := state.sessionItems(project)
	if len(rows) != 2 || rows[0].kind != sessionItemNew || rows[1].session.SessionID != "two" {
		t.Fatalf("search results = %#v", rows)
	}
}

func TestPreviewCachesShareByteBudget(t *testing.T) {
	s := newTestState(nil)
	cost := previewLinesCacheMaxBytes / 2
	rememberPreviewLines(s, previewLinesCacheEntry{key: "old", cost: cost})
	rememberPreviewLines(s, previewLinesCacheEntry{key: "new", cost: cost})
	s.rememberPreview("body", previewCacheEntry{text: "x"})
	if _, found := s.previewLinesCache["old"]; found {
		t.Fatal("text exhausted the combined budget without evicting old layout")
	}
	if _, found := s.previewLinesCache["new"]; !found || s.previewLinesBytes+s.previewCacheBytes > previewLinesCacheMaxBytes {
		t.Fatalf("newer layout missing or cache exceeds the shared budget: %d", s.previewLinesBytes+s.previewCacheBytes)
	}
}
