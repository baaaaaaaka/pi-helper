package tui

import (
	"context"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/history"
)

// List snapshots contain immutable project/session data. Only the UI goroutine
// accesses them. Selection and scroll are not cached with list contents.
type listViews struct {
	projectsValid, sessionsValid                        bool
	projectFilterValid, sessionFilterValid              bool
	projectBase                                         []projectItem
	sessionBase                                         []sessionItem
	projectRevision, sessionRevision, expansionRevision uint64
	cwd, projectFilter, sessionFilter                   string
	project                                             projectSelectionIdentity
	projects                                            []projectItem
	sessions                                            []sessionItem
}

func (s *uiState) projectItems(opts Options) []projectItem {
	v := &s.views
	if !v.projectsValid || v.projectRevision != s.projectRevision || v.cwd != opts.DefaultCwd {
		v.projectBase = buildProjectItems(s.projects, opts.DefaultCwd)
		for i := range v.projectBase {
			v.projectBase[i].searchLabel = strings.ToLower(v.projectBase[i].label)
		}
		v.projectFilterValid = false
		v.projectsValid = true
		v.projectRevision = s.projectRevision
		v.cwd = opts.DefaultCwd
		v.sessionsValid = false
	}
	if !v.projectFilterValid || v.projectFilter != s.projectFilter {
		if s.workers == nil {
			v.projects = filterProjects(v.projectBase, s.projectFilter)
		} else {
			v.projects = s.workers.projectFilter.request(v.projectBase, s.projectFilter)
		}
		v.projectFilter = s.projectFilter
		v.projectFilterValid = true
	}
	if s.workers != nil {
		applyFilter(&s.workers.projectFilter, &v.projects)
	}
	return v.projects
}
func (s *uiState) sessionItems(project history.Project) []sessionItem {
	v := &s.views
	identity := projectIdentity(project)
	if !v.sessionsValid || v.sessionRevision != s.projectRevision || v.expansionRevision != s.expansionRevision || v.project != identity {
		v.sessionBase = buildSessionItems(project, s.expandedSessions)
		for i := range v.sessionBase {
			v.sessionBase[i].searchLabel = strings.ToLower(v.sessionBase[i].label)
		}
		v.sessionFilterValid = false
		v.sessionsValid = true
		v.sessionRevision = s.projectRevision
		v.expansionRevision = s.expansionRevision
		v.project = identity
	}
	if !v.sessionFilterValid || v.sessionFilter != s.sessionFilter {
		if s.workers == nil {
			v.sessions = filterSessions(v.sessionBase, s.sessionFilter)
		} else {
			v.sessions = s.workers.sessionFilter.request(v.sessionBase, s.sessionFilter)
		}
		v.sessionFilter = s.sessionFilter
		v.sessionFilterValid = true
	}
	if s.workers != nil {
		applyFilter(&s.workers.sessionFilter, &v.sessions)
	}
	return v.sessions
}

type searchableItem interface {
	searchText() (label, lowercase string, pinned bool)
}

type listQuery[T searchableItem] struct {
	items  []T
	needle string
}

type listFilter[T searchableItem] struct {
	worker  *latestWorker[listQuery[T], []T]
	pending bool
}

func filterList[T searchableItem](ctx context.Context, q listQuery[T]) []T {
	needle := strings.ToLower(strings.TrimSpace(q.needle))
	if needle == "" {
		return q.items
	}
	var found []T
	for _, item := range q.items {
		if ctx.Err() != nil {
			return nil
		}
		label, lower, pinned := item.searchText()
		if lower == "" {
			lower = strings.ToLower(label)
		}
		if pinned || strings.Contains(lower, needle) {
			found = append(found, item)
		}
	}
	return found
}

func (f *listFilter[T]) request(items []T, needle string) []T {
	if needle == "" {
		f.worker.cancel()
		f.pending = false
		return items
	}
	f.pending = true
	f.worker.submit(listQuery[T]{items: items, needle: needle})
	return nil
}

func applyFilter[T searchableItem](f *listFilter[T], target *[]T) {
	if f.pending {
		if rows, ok := f.worker.take(); ok {
			f.pending = false
			*target = rows
		}
	}
}

func (s *uiState) searchingLists() bool {
	return s.workers != nil && (s.workers.projectFilter.pending || s.workers.sessionFilter.pending)
}
