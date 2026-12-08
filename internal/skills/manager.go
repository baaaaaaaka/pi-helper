package skills

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Manager struct {
	Store     *Store
	ConfigDir string
	CacheDir  string
	HomeDir   string
	Git       GitRunner
	Out       io.Writer
	now       func() time.Time
}

type ManagerOptions struct {
	ConfigDir         string
	CacheDir          string
	HomeDir           string
	Git               GitRunner
	Out               io.Writer
	Now               func() time.Time
	DetachGitTerminal bool
}

func NewManager(opts ManagerOptions) (*Manager, error) {
	configDir := filepath.Clean(strings.TrimSpace(opts.ConfigDir))
	if configDir == "" || configDir == "." {
		return nil, fmt.Errorf("empty skill subscription config dir")
	}
	cacheDir := filepath.Clean(strings.TrimSpace(opts.CacheDir))
	if cacheDir == "" || cacheDir == "." {
		base, err := os.UserCacheDir()
		if err != nil {
			return nil, fmt.Errorf("get user cache dir: %w", err)
		}
		cacheDir = filepath.Join(base, "pih", "skill-subscriptions")
	}
	store, err := NewStore(configDir)
	if err != nil {
		return nil, err
	}
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		home, _ = os.UserHomeDir() // An unresolved home is reported when a target is requested.
	}
	if home != "" {
		home = filepath.Clean(home)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	git := opts.Git
	if git == nil {
		git = ExecGitRunner{Timeout: 2 * time.Minute, detachTerminal: opts.DetachGitTerminal}
	}
	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	return &Manager{
		Store:     store,
		ConfigDir: configDir,
		CacheDir:  cacheDir,
		HomeDir:   home,
		Git:       git,
		Out:       out,
		now:       now,
	}, nil
}

func (m *Manager) Add(ctx context.Context, rawURL string, opts AddOptions) (Source, SyncResult, error) {
	var source Source
	var result SyncResult
	err := m.withOperationLock(ctx, func() error {
		var err error
		source, result, err = m.addUnlocked(ctx, rawURL, opts)
		return err
	})
	return source, result, err
}

func (m *Manager) addUnlocked(ctx context.Context, rawURL string, opts AddOptions) (Source, SyncResult, error) {
	known := []string(nil)
	if strings.Contains(rawURL, "github.com") || strings.Contains(rawURL, "gitlab") {
		rough, _ := ParseURL(rawURL, URLParseOptions{Name: opts.Name, Ref: opts.Ref, Path: opts.Path})
		if rough.RemoteURL != "" {
			known = knownRemoteRefs(ctx, m.Git, rough.RemoteURL)
		}
	}
	info, err := ParseURL(rawURL, URLParseOptions{Name: opts.Name, Ref: opts.Ref, Path: opts.Path, KnownRefs: known})
	if err != nil {
		return Source{}, SyncResult{}, err
	}
	targetKind := strings.TrimSpace(opts.TargetKind)
	if targetKind == "" {
		targetKind = TargetAgents
	}
	autoSync := true
	if opts.AutoSync != nil {
		autoSync = *opts.AutoSync
	}
	targetRoot, err := m.TargetRoot(targetKind)
	if err != nil {
		return Source{}, SyncResult{}, err
	}
	now := m.nowUTC()
	source := Source{
		ID:         stableID(info.Name, info.RemoteURL, info.Path),
		Name:       info.Name,
		URL:        strings.TrimSpace(rawURL),
		RemoteURL:  info.RemoteURL,
		Provider:   info.Provider,
		Ref:        info.Ref,
		Path:       info.Path,
		TargetKind: targetKind,
		TargetRoot: targetRoot,
		AutoSync:   autoSync,
		AddedAt:    now,
		UpdatedAt:  now,
	}
	existing, ok, err := m.Store.Source(source.ID)
	if err != nil {
		return Source{}, SyncResult{}, err
	}
	if ok && !existing.AddedAt.IsZero() {
		source.AddedAt = existing.AddedAt
	}
	state, _, err := m.Store.SourceState(source.ID)
	if err != nil {
		return Source{}, SyncResult{}, err
	}
	state.ID, state.Status, state.LastError = source.ID, StatusSyncing, ""
	if err := m.Store.PutSubscription(source, state); err != nil {
		return Source{}, SyncResult{}, err
	}
	result := m.syncOne(ctx, source, manualSync)
	if result.Error != nil {
		return source, result, result.Error
	}
	return source, result, nil
}

func (m *Manager) Remove(ctx context.Context, idOrName string) (Source, error) {
	var source Source
	err := m.withOperationLock(ctx, func() error {
		var err error
		source, err = m.removeUnlocked(idOrName)
		return err
	})
	return source, err
}

func (m *Manager) removeUnlocked(idOrName string) (Source, error) {
	cfg, err := m.Store.LoadConfig()
	if err != nil {
		return Source{}, err
	}
	for _, source := range cfg.Sources {
		if !sourceMatches(source, idOrName) {
			continue
		}
		if err := removeManagedSkills(source.TargetRoot, source.ID); err != nil {
			return Source{}, err
		}
		if err := m.Store.DeleteSubscription(source.ID); err != nil {
			return Source{}, err
		}
		return source, nil
	}
	return Source{}, fmt.Errorf("skill source %q not found", idOrName)
}

func (m *Manager) List(ctx context.Context) ([]StatusEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := m.Store.LoadConfig()
	if err != nil {
		return nil, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		return nil, err
	}
	entries := make([]StatusEntry, 0, len(cfg.Sources))
	for _, source := range cfg.Sources {
		source = normalizeSourceRemoteForGit(source)
		state, ok := sourceStateByID(st, source.ID)
		if !ok {
			state = SourceState{ID: source.ID, Status: StatusReady}
		}
		changes, err := m.LocalChangesForSource(source, state)
		if err != nil {
			return nil, err
		}
		if len(changes) > 0 {
			state.Status = StatusModified
		}
		entries = append(entries, StatusEntry{Source: source, State: state})
	}
	foreign, err := m.cxpEntries()
	if err != nil {
		return nil, err
	}
	entries = append(entries, foreign...)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Source.Name < entries[j].Source.Name })
	return entries, nil
}

func (m *Manager) Sync(ctx context.Context, opts SyncOptions) ([]SyncResult, error) {
	var results []SyncResult
	err := m.withOperationLock(ctx, func() error {
		var err error
		results, err = m.syncUnlocked(ctx, opts)
		return err
	})
	return results, err
}

func (m *Manager) syncUnlocked(ctx context.Context, opts SyncOptions) ([]SyncResult, error) {
	cfg, err := m.Store.LoadConfig()
	if err != nil {
		return nil, err
	}
	var selected []Source
	for _, source := range cfg.Sources {
		if opts.All || strings.TrimSpace(opts.Name) == "" || sourceMatches(source, opts.Name) {
			selected = append(selected, normalizeSourceRemoteForGit(source))
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("skill source %q not found", opts.Name)
	}
	return m.syncSources(ctx, selected, manualSync)
}

type syncMode uint8

const (
	manualSync syncMode = iota
	dailySync
	maxParallelSyncs = 4
)

func (m *Manager) syncSources(ctx context.Context, sources []Source, mode syncMode) ([]SyncResult, error) {
	results := make([]SyncResult, len(sources))
	for start := 0; start < len(sources); start += maxParallelSyncs {
		var group sync.WaitGroup
		for i := start; i < min(start+maxParallelSyncs, len(sources)); i++ {
			group.Go(func() {
				results[i] = m.syncOne(ctx, sources[i], mode)
			})
		}
		group.Wait()
	}
	var failures []string
	for _, result := range results {
		if result.Error != nil {
			failures = append(failures, result.Source.Name+": "+result.Error.Error())
		}
	}
	if len(failures) > 0 {
		return results, errors.New(strings.Join(failures, "\n"))
	}
	return results, nil
}

func (m *Manager) syncOne(ctx context.Context, source Source, mode syncMode) SyncResult {
	result := SyncResult{Source: source}
	if err := m.Store.SetSyncing(source.ID); err != nil {
		result.Error = err
		return result
	}
	current, ok, err := m.Store.SourceState(source.ID)
	if err != nil {
		return m.recordSyncFailure(source, result, err, mode)
	}
	if ok {
		changes, err := m.LocalChangesForSource(source, current)
		if err != nil {
			return m.recordSyncFailure(source, result, err, mode)
		}
		if len(changes) > 0 {
			return m.recordSyncFailure(source, result, fmt.Errorf("local modifications detected in %s; run `pih skills push` before syncing", source.Name), mode)
		}
	}
	mirror, err := ensureBareMirror(ctx, m.Git, m.CacheDir, source)
	if err != nil {
		return m.recordSyncFailure(source, result, err, mode)
	}
	commit, err := fetchSource(ctx, m.Git, mirror, source)
	if err != nil {
		return m.recordSyncFailure(source, result, err, mode)
	}
	trees, err := scanSkillsFromGitTree(ctx, m.Git, mirror, source, commit, filepath.Join(m.CacheDir, "tools"), ensureManagedGitLFS)
	if err != nil {
		return m.recordSyncFailure(source, result, err, mode)
	}
	installed, err := publishSkills(source.TargetRoot, source, commit, trees, m.nowUTC())
	if err != nil {
		return m.recordSyncFailure(source, result, err, mode)
	}
	state := SourceState{
		ID:              source.ID,
		Status:          StatusReady,
		LastSyncAt:      m.nowUTC(),
		LastCommit:      commit,
		InstalledSkills: installed,
	}
	if mode == dailySync {
		state.LastAutoSyncDay = m.todayString()
	}
	if err := m.Store.SaveSync(state); err != nil {
		result.Error = err
		return result
	}
	result.Commit = commit
	result.Installed = installed
	result.State = state
	return result
}

func (m *Manager) recordSyncFailure(source Source, result SyncResult, err error, mode syncMode) SyncResult {
	status := StatusSyncFailed
	if strings.Contains(strings.ToLower(err.Error()), "authentication hint") {
		status = StatusAuthRequired
	}
	if strings.Contains(strings.ToLower(err.Error()), "skill.md") || strings.Contains(strings.ToLower(err.Error()), "invalid") {
		status = StatusInvalid
	}
	if strings.Contains(strings.ToLower(err.Error()), "local modifications") {
		status = StatusModified
	}
	state := SourceState{
		ID:         source.ID,
		Status:     status,
		LastError:  err.Error(),
		LastSyncAt: time.Time{},
	}
	if mode == dailySync {
		state.LastAutoSyncDay = m.todayString()
	}
	saveErr := m.Store.SaveFailure(state)
	if previous, ok, loadErr := m.Store.SourceState(source.ID); loadErr == nil && ok {
		state = previous
	} else {
		saveErr = errors.Join(saveErr, loadErr)
	}
	err = errors.Join(err, saveErr)
	result.State = state
	result.Error = err
	return result
}

func (m *Manager) TargetRoot(kind string) (string, error) {
	switch strings.TrimSpace(kind) {
	case "", TargetAgents:
		if strings.TrimSpace(m.HomeDir) == "" {
			return "", fmt.Errorf("cannot resolve user home for ~/.agents/skills")
		}
		return filepath.Join(m.HomeDir, ".agents", "skills"), nil
	default:
		return "", fmt.Errorf("unknown skill target %q", kind)
	}
}

func (m *Manager) LocalChanges(ctx context.Context, name string) ([]LocalChange, error) {
	entries, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	var changes []LocalChange
	for _, entry := range entries {
		if strings.TrimSpace(name) != "" && !sourceMatches(entry.Source, name) {
			continue
		}
		if entry.State.Status == StatusManagedByCxp {
			continue
		}
		sourceChanges, err := m.LocalChangesForSource(entry.Source, entry.State)
		if err != nil {
			return nil, err
		}
		changes = append(changes, sourceChanges...)
	}
	if strings.TrimSpace(name) != "" && len(changes) == 0 {
		found := false
		for _, entry := range entries {
			if entry.State.Status != StatusManagedByCxp && sourceMatches(entry.Source, name) {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("skill source %q not found", name)
		}
	}
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Source.Name != changes[j].Source.Name {
			return changes[i].Source.Name < changes[j].Source.Name
		}
		return changes[i].RelPath < changes[j].RelPath
	})
	return changes, nil
}

func (m *Manager) LocalChangesForSource(source Source, state SourceState) ([]LocalChange, error) {
	var all []LocalChange
	for _, skill := range state.InstalledSkills {
		manifest, ok, err := readOwnedManifest(skill.TargetPath)
		if err != nil {
			return nil, err
		}
		if !ok || manifest.SourceID != source.ID {
			continue
		}
		changes, err := localChangesForManifest(skill.TargetPath, manifest)
		if err != nil {
			return nil, err
		}
		for i := range changes {
			changes[i].Source = source
			changes[i].Skill = skill
			changes[i].SourcePath = pathJoinSlash(skill.SourcePath, changes[i].RelPath)
			changes[i].Commit = manifest.Commit
		}
		all = append(all, changes...)
	}
	return all, nil
}

func (m *Manager) StartDailyAutoSync(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := m.withOperationLock(ctx, func() error { return m.dailySyncUnlocked(ctx) }); err != nil {
			fmt.Fprintf(m.Out, "skill auto-sync: %v\n", err)
		}
	}()
	return done
}

func (m *Manager) dailySyncUnlocked(ctx context.Context) error {
	cfg, err := m.Store.LoadConfig()
	if err != nil {
		return err
	}
	today := m.todayString()
	var selected []Source
	for _, source := range cfg.Sources {
		if !source.AutoSync {
			continue
		}
		day, err := m.Store.LastAutoSyncDay(source.ID)
		if err != nil {
			return err
		}
		if day != today {
			selected = append(selected, normalizeSourceRemoteForGit(source))
		}
	}
	_, err = m.syncSources(ctx, selected, dailySync)
	return err
}

func (m *Manager) todayString() string {
	return m.now().Format("2006-01-02")
}

func (m *Manager) nowUTC() time.Time {
	return m.now().UTC().Truncate(time.Second)
}

func pathJoinSlash(base, rel string) string {
	if strings.TrimSpace(base) == "" {
		return filepath.ToSlash(rel)
	}
	return strings.Trim(strings.ReplaceAll(base, "\\", "/"), "/") + "/" + strings.Trim(strings.ReplaceAll(rel, "\\", "/"), "/")
}
