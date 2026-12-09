package tui

import (
	"context"
	"errors"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/gdamore/tcell/v2"
)

type UpdateRequested struct{}

func (UpdateRequested) Error() string { return "update requested" }

type SkillsRequested struct{}

func (SkillsRequested) Error() string { return "skills requested" }

type ProxyToggleRequested struct {
	Enable        bool
	RequireConfig bool
}

func (ProxyToggleRequested) Error() string { return "proxy toggle requested" }

var errQuit = errors.New("quit")

const updateErrorDisplayDuration = 4 * time.Second
const previewLinesCacheMaxEntries = 6
const previewLinesCacheMaxBytes = 24 * 1024 * 1024

type Selection struct {
	Action        SelectionAction
	RowKind       SelectionRowKind
	SourceSession session.SessionID
	Project       history.Project
	Session       history.Session
	Cwd           string
	UseProxy      bool
}

type SelectionAction string

const (
	SelectionActionOpen SelectionAction = "open"
	SelectionActionFork SelectionAction = "fork"
)

type SelectionRowKind string

const (
	SelectionRowKindNew          SelectionRowKind = "new"
	SelectionRowKindMain         SelectionRowKind = "main"
	SelectionRowKindChildSession SelectionRowKind = "child"
)

type Options struct {
	Now             func() time.Time
	Screen          tcell.Screen
	InitialProjects []history.Project
	ReadPreview     func(context.Context, session.SessionID, int) (string, error)
	LoadStatus      func(context.Context) (StatusSnapshots, error)
	OpenSkills      func(context.Context) error
	Report          func(error)
	Monochrome      bool
	// LoadProjects returns a snapshot; callers must not mutate its slices after return.
	LoadProjects func(context.Context) ([]history.Project, error)
	// LoadInitialProjects can publish one usable recent snapshot before returning
	// the complete snapshot. It is called only at selector startup.
	LoadInitialProjects func(context.Context, func([]history.Project)) ([]history.Project, error)
	Version             string
	CheckUpdate         func(context.Context) UpdateStatus
	PreviewMessages     int
	ProxyEnabled        bool
	ProxyConfigured     bool
	ProxyPending        bool
	RefreshInterval     time.Duration
	DefaultCwd          string
	// OnReady runs once after drawing the first frame, before handling input.
	OnReady func() error
}

type uiEvent struct {
	when time.Time
	kind string
}

func (e *uiEvent) When() time.Time { return e.when }

func postUIEvent(ctx context.Context, done <-chan struct{}, screen tcell.Screen, event *uiEvent) {
	if err := screen.PostEvent(event); !errors.Is(err, tcell.ErrEventQFull) {
		return
	}
	if queue, ok := screen.(interface {
		EventQ() chan tcell.Event
		StopQ() <-chan struct{}
	}); ok {
		select {
		case queue.EventQ() <- event:
		case <-queue.StopQ():
		case <-done:
		case <-ctx.Done():
		}
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	default:
		// Screen adapters can provide PostEventWait without exposing tcell's queue.
		screen.PostEventWait(event)
	}
}

type previewEvent struct {
	cacheKey string
	meta     previewCacheMeta
	text     string
	err      error
}

const previewFilterVersion = history.SessionPreviewFilterVersion

type previewCacheMeta struct {
	headerID      string
	path          string
	size          int64
	modTime       time.Time
	filterVersion string
	maxMessages   int
}

func (m previewCacheMeta) equal(other previewCacheMeta) bool {
	return m.path == other.path && m.headerID == other.headerID &&
		m.size == other.size &&
		m.modTime.Equal(other.modTime) &&
		m.filterVersion == other.filterVersion &&
		m.maxMessages == other.maxMessages
}

type previewCacheEntry struct {
	text     string
	meta     previewCacheMeta
	revision string
}

type previewErrorEntry struct {
	message string
	meta    previewCacheMeta
}

type previewLinesCacheEntry struct {
	body      string
	bodyLines []string
	width     int
	key       string
	lines     []string
	cost      int
}

type projectLoadEvent struct {
	projects []history.Project
	err      error
	recent   bool
}

type rect struct {
	y int
	x int
	h int
	w int
}

type layout struct {
	projects rect
	sessions rect
	preview  rect
	mode     string
}

type listState struct {
	selected int
	scroll   int
}

type previewState struct {
	scroll int
}

type projectItem struct {
	searchLabel   string
	label         string
	project       history.Project
	isCurrent     bool
	alwaysVisible bool
}

type sessionItem struct {
	searchLabel   string
	label         string
	session       history.Session
	child         history.ChildSession
	parentSession history.Session
	kind          sessionItemKind
	alwaysVisible bool
}

type sessionItemKind string

const (
	sessionItemNew          sessionItemKind = "new"
	sessionItemMain         sessionItemKind = "main"
	sessionItemChildSession sessionItemKind = "child"
)

type selectionIdentity struct {
	project projectSelectionIdentity
	session sessionSelectionIdentity
}

type projectSelectionIdentity struct {
	path string
	key  string
}

type sessionSelectionIdentity struct {
	kind   sessionItemKind
	parent sessionObjectSelectionIdentity
	item   sessionObjectSelectionIdentity
}

type sessionObjectSelectionIdentity struct {
	sessionID string
	filePath  string
}

type uiState struct {
	now               func() time.Time
	statusRequestedAt time.Time
	marks             map[session.SessionID]Mark
	showLegend        bool
	legendScroll      int
	statusPending     bool
	views             listViews
	projectRevision   uint64
	expansionRevision uint64
	workers           *uiWorkers
	layoutSubmitted   string
	layoutRequest     string
	layoutPending     bool
	previewCacheOrder []string
	previewCacheBytes int

	projects         []history.Project
	loadError        error
	loadingProjects  bool
	loadingStartedAt time.Time
	focus            string
	lastListFocus    string
	inputMode        string
	inputBuffer      string
	projectFilter    string
	sessionFilter    string
	projectState     listState
	sessionState     listState
	previewState     previewState
	// currentSelection is captured from the last rendered frame; pendingSelection
	// reapplies it once after an automatic refresh has replaced the backing lists.
	currentSelection selectionIdentity
	pendingSelection selectionIdentity
	updateStatus     *UpdateStatus
	updateErrorUntil time.Time
	updateErrorTimer *time.Timer

	proxyEnabled    bool
	proxyConfigured bool
	proxyPending    bool

	expandedSessions  map[string]bool
	previewCache      map[string]previewCacheEntry
	previewError      map[string]previewErrorEntry
	previewLoading    map[string]previewCacheMeta
	previewLines      previewLinesCacheEntry
	previewLinesCache map[string]previewLinesCacheEntry
	previewLinesOrder []string
	previewLinesBytes int
	previewSearch     string
	previewSearchBuf  string
	previewMatches    []int
	previewMatchIdx   int
	previewSearchKey  string
	statusHeight      int
}

const (
	loadingInterval = 125 * time.Millisecond
	updateInterval  = 5 * time.Minute
)

type selector struct {
	state       *uiState
	opts        Options
	screen      tcell.Screen
	done        chan struct{}
	projects    chan projectLoadEvent
	updates     chan UpdateStatus
	previews    chan previewEvent
	statuses    *latestWorker[struct{}, statusResult]
	stopLoading context.CancelFunc
}

func SelectSession(parent context.Context, opts Options) (*Selection, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	return selectSession(ctx, opts, startStatus(ctx, opts))
}

func selectSession(parent context.Context, opts Options, status *statusWorker) (*Selection, error) {
	if opts.LoadProjects == nil {
		return nil, errors.New("LoadProjects is required")
	}
	screen, err := initScreen(opts.Screen)
	if err != nil {
		return nil, err
	}
	defer screen.Fini()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	s := newSelector(ctx, screen, opts)
	defer close(s.done)
	defer s.stopUpdateTimer()
	defer func() {
		if s.stopLoading != nil {
			s.stopLoading()
		}
	}()
	if status != nil {
		s.statuses = status.latestWorker
		s.state.statusRequestedAt = status.started
		s.state.statusPending = true
		s.state.applyStatus(opts, s.statuses)
	}
	if err := draw(screen, s.state, opts, s.previews); err != nil {
		return nil, err
	}
	go s.load(ctx)
	if opts.OnReady != nil {
		if err := opts.OnReady(); err != nil {
			return nil, err
		}
	}
	s.start(ctx)
	if status != nil {
		go s.watchStatus(ctx, status.changed)
	}
	return s.loop(ctx)
}

func initScreen(screen tcell.Screen) (tcell.Screen, error) {
	if screen == nil {
		var err error
		screen, err = tcell.NewScreen()
		if err != nil {
			return nil, err
		}
	}
	if err := screen.Init(); err != nil {
		return nil, err
	}
	return screen, nil
}

func newSelector(ctx context.Context, screen tcell.Screen, opts Options) *selector {
	s := &selector{
		opts: opts, screen: screen, done: make(chan struct{}),
		projects: make(chan projectLoadEvent, 2),
		updates:  make(chan UpdateStatus, 1),
		previews: make(chan previewEvent, 1),
	}
	s.state = &uiState{
		now:              opts.now,
		loadingProjects:  true,
		loadingStartedAt: opts.now(),
		projects:         opts.InitialProjects,
		focus:            "projects", lastListFocus: "projects",
		proxyEnabled: opts.ProxyEnabled, proxyConfigured: opts.ProxyConfigured, proxyPending: opts.ProxyPending,
		expandedSessions:  make(map[string]bool),
		previewCache:      make(map[string]previewCacheEntry),
		previewError:      make(map[string]previewErrorEntry),
		previewLoading:    make(map[string]previewCacheMeta),
		previewLinesCache: make(map[string]previewLinesCacheEntry),
		statusHeight:      1,
	}
	s.state.workers = newUIWorkers(ctx, s.done, screen, opts)
	return s
}

func (s *selector) start(ctx context.Context) {
	loading, stop := context.WithCancel(ctx)
	s.stopLoading = stop
	go s.tick(loading, loadingInterval, "loading")
	if s.opts.CheckUpdate != nil {
		go s.checkUpdates(ctx)
	}
	if s.opts.RefreshInterval > 0 {
		go s.tick(ctx, s.opts.RefreshInterval, "refresh")
	}
	go func() {
		select {
		case <-s.done:
		case <-ctx.Done():
			// PollEvent must wake even when the work context is already canceled.
			postUIEvent(context.Background(), s.done, s.screen, &uiEvent{kind: "quit"})
		}
	}()
}

func (s *selector) load(ctx context.Context) {
	send := func(ev projectLoadEvent) {
		select {
		case <-ctx.Done():
			return
		case s.projects <- ev:
		}
		postUIEvent(ctx, s.done, s.screen, &uiEvent{when: s.opts.now(), kind: "load"})
	}
	var projects []history.Project
	var err error
	if s.opts.LoadInitialProjects != nil {
		projects, err = s.opts.LoadInitialProjects(ctx, func(recent []history.Project) {
			if len(recent) > 0 {
				send(projectLoadEvent{projects: recent, recent: true})
			}
		})
	} else {
		projects, err = s.opts.LoadProjects(ctx)
	}
	send(projectLoadEvent{projects: projects, err: err})
}

func (s *selector) tick(ctx context.Context, interval time.Duration, kind string) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			postUIEvent(ctx, s.done, s.screen, &uiEvent{when: s.opts.now(), kind: kind})
		}
	}
}

func (s *selector) checkUpdates(ctx context.Context) {
	ticker := time.NewTicker(updateInterval)
	defer ticker.Stop()
	for {
		value := s.opts.CheckUpdate(ctx)
		select {
		case <-s.updates:
		default:
		}
		select {
		case s.updates <- value:
			postUIEvent(ctx, s.done, s.screen, &uiEvent{when: s.opts.now(), kind: "update"})
		case <-ctx.Done():
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *selector) loop(ctx context.Context) (*Selection, error) {
	for ctx.Err() == nil {
		switch ev := s.screen.PollEvent().(type) {
		case nil:
			return nil, ctx.Err()
		case *uiEvent:
			s.applyEvent(ctx, ev)
		case *tcell.EventResize:
			s.screen.Sync()
		case *tcell.EventKey:
			selection, err := handleKey(ctx, s.screen, s.state, s.opts, ev)
			if errors.Is(err, errQuit) {
				return nil, nil
			}
			if err != nil || selection != nil {
				return selection, err
			}
		}
		s.state.applyWorkerResults()
		s.state.applyStatus(s.opts, s.statuses)
		if err := draw(s.screen, s.state, s.opts, s.previews); err != nil {
			return nil, err
		}
	}
	return nil, ctx.Err()
}

func (s *selector) applyEvent(ctx context.Context, event *uiEvent) {
	switch event.kind {
	case "load":
		select {
		case result := <-s.projects:
			s.applyProjects(result)
		default:
		}
	case "update":
		select {
		case value := <-s.updates:
			s.applyUpdate(ctx, value)
		default:
		}
	case "status-tick":
		s.state.requestStatusAt(s.statuses, s.opts.now())
	case "refresh":
		if !s.state.loadingProjects {
			refreshStatePreserveSelection(ctx, s.state, s.opts)
		}
	}
}

func (s *selector) applyProjects(result projectLoadEvent) {
	state := s.state
	if !result.recent {
		s.stopLoading()
	}
	state.loadingProjects = result.recent
	if result.err == nil || len(state.projects) == 0 {
		state.pendingSelection = state.currentSelection
		state.projects = result.projects
		state.projectRevision++
	}
	state.loadError = result.err
}

func (s *selector) applyUpdate(ctx context.Context, value UpdateStatus) {
	state := s.state
	state.updateStatus = &value
	s.stopUpdateTimer()
	state.updateErrorUntil = time.Time{}
	if value.Error != "" && !value.Supported {
		state.updateErrorUntil = s.opts.now().Add(updateErrorDisplayDuration)
		state.updateErrorTimer = time.AfterFunc(updateErrorDisplayDuration, func() {
			postUIEvent(ctx, s.done, s.screen, &uiEvent{when: s.opts.now(), kind: "update"})
		})
	}
}

func (s *selector) stopUpdateTimer() {
	if s.state.updateErrorTimer != nil {
		s.state.updateErrorTimer.Stop()
		s.state.updateErrorTimer = nil
	}
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}
