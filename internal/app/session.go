package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/history"
)

const (
	maxSessionHeader = 64 << 10
	maxHistoryDepth  = 32
)

type sessionHeader struct {
	Type, ID, Cwd string
}

func resolveSession(ctx context.Context, root, catalogPath, selector string) (session.SessionID, string, error) {
	switch {
	case filepath.IsAbs(selector):
		return readSession(selector)
	case selector == "":
		return session.SessionID{}, "", errors.New("session ID or path is required")
	}
	if id, err := piagent.ParseThreadID(selector); err == nil {
		return checkSession(id)
	}
	catalog, err := history.NewCatalog(history.Config{Root: root, CachePath: catalogPath})
	if err != nil {
		return session.SessionID{}, "", err
	}
	pages, err := catalog.Refresh(ctx)
	if err != nil {
		return session.SessionID{}, "", err
	}
	id, err := sessionByID(pages, selector)
	if err != nil {
		return session.SessionID{}, "", err
	}
	return checkSession(id)
}

func sessionByID(projects []history.Project, selector string) (session.SessionID, error) {
	var match session.SessionID
	remember := func(s history.Session) error {
		if s.SessionID != selector {
			return nil
		}
		if match.Path != "" && match != s.Identity() {
			return fmt.Errorf("session ID %q matches multiple paths", selector)
		}
		match = s.Identity()
		return nil
	}
	for _, project := range projects {
		for _, entry := range project.Sessions {
			if err := visitSession(entry, remember, maxHistoryDepth); err != nil {
				return session.SessionID{}, err
			}
		}
	}
	if match.Path == "" {
		return match, fmt.Errorf("session %q was not found", selector)
	}
	return match, nil
}

func visitSession(s history.Session, visit func(history.Session) error, depth int) error {
	if err := visit(s); err != nil || depth == 0 {
		return err
	}
	for _, child := range s.Children {
		if err := visitSession(child.AsSession(s.ProjectPath), visit, depth-1); err != nil {
			return err
		}
	}
	return nil
}

func resolveTeamSession(root string, target session.SessionID) (session.SessionID, error) {
	rel, err := filepath.Rel(root, target.Path)
	if err == nil && filepath.IsLocal(rel) {
		return target, nil
	}
	project := filepath.Dir(target.Path)
	if filepath.Base(filepath.Dir(project)) != "sessions" || !strings.HasPrefix(filepath.Base(project), "--") {
		return target, nil
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return session.SessionID{}, err
	}
	if rel, err := filepath.Rel(canonical, target.Path); err == nil && filepath.IsLocal(rel) {
		return target, nil
	}
	// Verify the copied header even when the old home is still mounted.
	copied, err := filepath.EvalSymlinks(filepath.Join(canonical, filepath.Base(project), filepath.Base(target.Path)))
	if err != nil {
		return session.SessionID{}, err
	}
	rel, err = filepath.Rel(canonical, copied)
	if err != nil || !filepath.IsLocal(rel) {
		return session.SessionID{}, errors.New("Pi session copy resolves outside the sessions directory")
	}
	target.Path = copied
	id, _, err := checkSession(target)
	return id, err
}

func checkSession(target session.SessionID) (session.SessionID, string, error) {
	actual, cwd, err := readSession(target.Path)
	if err == nil && target.HeaderID != actual.HeaderID {
		err = errors.New("Pi session identity changed")
	}
	return actual, cwd, err
}

func readSession(path string) (id session.SessionID, cwd string, err error) {
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return id, cwd, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return id, cwd, err
	}
	if !info.Mode().IsRegular() {
		return id, cwd, errors.New("Pi session path must name a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return id, cwd, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	line, err := bufio.NewReaderSize(f, maxSessionHeader).ReadSlice('\n')
	if err != nil {
		return id, cwd, err
	}
	var header sessionHeader
	if err := json.Unmarshal(line, &header); err != nil {
		return id, cwd, err
	}
	if header.Type != "session" || strings.TrimSpace(header.ID) == "" || !filepath.IsAbs(header.Cwd) {
		return id, cwd, errors.New("invalid Pi session header")
	}
	return session.SessionID{Path: path, HeaderID: header.ID}, filepath.Clean(header.Cwd), nil
}
