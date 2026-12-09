package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const (
	historyForkPrefix = "history-fork:"
	historyNewPrefix  = "history-new:"
)

func OpenHistoryFork(ctx context.Context, dir string, parent session.SessionID, size attach.Size) (attach.Link, error) {
	return OpenTerminal(ctx, dir, historyForkPrefix+piagent.ThreadID(parent), size)
}

func OpenHistoryNew(ctx context.Context, dir, cwd string, size attach.Size) (attach.Link, error) {
	return OpenTerminal(ctx, dir, historyNewPrefix+cwd, size)
}

func (h *hostPool) historyTerminalTarget(ctx context.Context, selector string) (session.SessionID, string, error) {
	if cwd, ok := strings.CutPrefix(selector, historyNewPrefix); ok {
		if !filepath.IsAbs(cwd) {
			return session.SessionID{}, "", errors.New("Pi working directory must be absolute")
		}
		info, err := os.Stat(cwd)
		if err != nil {
			return session.SessionID{}, "", err
		}
		if !info.IsDir() {
			return session.SessionID{}, "", errors.New("Pi working directory is not a directory")
		}
		return session.SessionID{}, cwd, nil
	}
	if parent, ok := strings.CutPrefix(selector, historyForkPrefix); ok {
		return h.historyFork(ctx, parent)
	}
	return resolveSession(ctx, h.cfg.SessionsDir(), filepath.Join(h.cfg.RuntimeDir, "history.sqlite"), selector)
}

func (h *hostPool) historyFork(ctx context.Context, parent string) (session.SessionID, string, error) {
	id, err := piagent.ParseThreadID(parent)
	if err != nil {
		return session.SessionID{}, "", err
	}
	id, cwd, err := checkSession(id)
	if err != nil {
		return session.SessionID{}, "", err
	}
	agent := piagent.New(piagent.Config{Hosts: h, Pi: piagent.PiModels{Now: h.cfg.Now}})
	child, err := agent.Fork(ctx, 0, piagent.ThreadID(id), "", cwd)
	if err != nil {
		return session.SessionID{}, "", err
	}
	target, err := piagent.ParseThreadID(child.ThreadID)
	return target, cwd, err
}
