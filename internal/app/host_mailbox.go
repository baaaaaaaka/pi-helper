package app

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/core/sessionlease"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const hostHandoffLimit = 5 * time.Second

type hostInbox struct {
	mail     *exchange.Store
	pool     *hostPool
	host     string
	filesDir string
	scopeDir string
	now      func() time.Time
	log      *diagnostics
	handoffs *hostHandoffs
}

func (r teamsRuntime) hostInbox() hostInbox {
	return hostInbox{mail: r.mail, pool: r.hosts, host: r.self.Host, now: r.now, log: r.log,
		filesDir: r.filesDir(), scopeDir: filepath.Dir(r.cfg.Anchor), handoffs: newHostHandoffs()}
}

func (r teamsRuntime) filesDir() string {
	return filepath.Join(filepath.Dir(r.cfg.Anchor), "core-files")
}

func (r teamsRuntime) newAgent(ctx context.Context, st *store.Store) (engine.Agent, error) {
	models, err := r.hosts.models(ctx)
	if err != nil {
		return nil, err
	}
	return piagent.New(piagent.Config{Hosts: r.hosts, Pi: models,
		ResolveSession: func(id session.SessionID) (session.SessionID, error) { return resolveTeamSession(r.sessions, id) },
		Remote: &piagent.Remote{Mailbox: r.mail, Fence: st.Fence, Route: r.hosts.remoteRoute,
			Admit: r.hosts.admitRemote, FilesDir: r.filesDir(),
			RequestID: rand.Text, ObserveFailure: func() { r.log.failure("Remote Pi observation") }}}), nil
}

func (h *hostPool) admitRemote() (func(), bool) {
	if !h.admissions.begin() {
		return nil, false
	}
	return h.admissions.end, true
}

func (h *hostPool) remoteRoute(id session.SessionID) (host, path string, err error) {
	root, err := filepath.EvalSymlinks(h.cfg.SessionsDir())
	if err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(root, id.Path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", "", nil
	}
	manager, err := sessionlease.New(root, h.self, h.cfg.Now)
	if err != nil {
		return "", "", err
	}
	for _, key := range [...]string{hostSessionKey(root, id), id.Path} {
		snapshot, err := manager.Inspect(key)
		if err != nil {
			return "", "", err
		}
		if !manager.WriterGone(snapshot) && !strings.EqualFold(snapshot.Owner.Host, h.self.Host) {
			return snapshot.Owner.Host, filepath.ToSlash(rel), nil
		}
	}
	return "", "", nil
}

func (m hostInbox) run(ctx context.Context) {
	defer m.handoffs.wg.Wait()
	tick := time.NewTicker(mailboxInterval)
	defer tick.Stop()
	var after string
	for ctx.Err() == nil {
		m.retryAdmissions()
		after = m.drain(ctx, after)
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

func (m hostInbox) drain(ctx context.Context, after string) string {
	ids, err := m.mail.HostIDs(m.host, after)
	if err != nil {
		m.log.failure("Host mailbox read")
		return ""
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return ""
		}
		if err := m.handle(ctx, id); err != nil && ctx.Err() == nil {
			m.log.failure("Host mailbox handoff")
		}
		after = id
	}
	if len(ids) == 0 {
		return ""
	}
	return after
}

func (m hostInbox) handle(ctx context.Context, id string) error {
	if lease.KillSwitch(m.scopeDir) {
		return nil
	}
	observeCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, hostHandoffLimit)
	defer cancel()
	at := m.now()
	if err := m.mail.RecoverHost(ctx, m.host, id, at, m.recover); err != nil {
		return err
	}
	release, allowed := m.pool.admitRemote()
	if allowed {
		defer release()
	} else {
		isCancel, err := m.mail.IsHostCancel(m.host, id)
		if err != nil || !isCancel {
			return err
		}
	}
	if !m.handoffs.take() {
		return nil
	}
	var observer *piagent.RemoteAdmission
	err := m.mail.DeliverHost(ctx, m.host, id, at, func(ctx context.Context, req exchange.HostRequest) (exchange.CLIResult, error) {
		receipt, watch, err := m.deliver(ctx, observeCtx, req)
		observer = watch
		return receipt, err
	})
	if err == nil && observer != nil {
		m.watchAdmission(observeCtx, id, observer)
	} else {
		if observer != nil {
			observer.Close()
		}
		m.handoffs.give()
	}
	return err
}

func (m hostInbox) target(req exchange.HostRequest) (session.SessionID, error) {
	root, err := filepath.EvalSymlinks(m.pool.cfg.SessionsDir())
	if err != nil {
		return session.SessionID{}, err
	}
	rel, err := mailboxSessionPath(root, req.SessionPath)
	if err != nil {
		return session.SessionID{}, err
	}
	path, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		return session.SessionID{}, err
	}
	rel, err = filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return session.SessionID{}, errors.New("remote Pi session resolves outside the session root")
	}
	return session.SessionID{Path: path, HeaderID: req.SessionID}, nil
}

func mailboxSessionPath(root, stored string) (string, error) {
	rel := filepath.FromSlash(stored)
	if filepath.IsAbs(rel) {
		// rc.3 stored the canonical path instead of a path relative to the shared root.
		var err error
		rel, err = filepath.Rel(root, rel)
		if err != nil {
			return "", err
		}
	}
	if !filepath.IsLocal(rel) || filepath.Ext(rel) != ".jsonl" {
		return "", errors.New("invalid remote Pi session path")
	}
	return rel, nil
}

func (m hostInbox) recover(ctx context.Context, req exchange.HostRequest) (exchange.CLIResult, bool, error) {
	id, err := m.target(req)
	if errors.Is(err, os.ErrNotExist) {
		return exchange.CLIResult{}, false, nil
	}
	if err != nil {
		return exchange.CLIResult{}, false, err
	}
	return piagent.RecoverRemote(ctx, id, req)
}

func (m hostInbox) deliver(ctx, observeCtx context.Context, req exchange.HostRequest) (exchange.CLIResult, *piagent.RemoteAdmission, error) {
	id, err := m.target(req)
	if err != nil {
		return exchange.CLIResult{Error: err.Error()}, nil, nil
	}
	for i, image := range req.Images {
		if image == "" {
			continue
		}
		rel := filepath.FromSlash(image)
		if !filepath.IsLocal(rel) || rel == "." {
			return exchange.CLIResult{Error: "invalid remote Pi attachment path"}, nil, nil
		}
		req.Images[i] = filepath.Join(m.filesDir, rel)
	}
	req.Message = req.MessageAtFilesDir(m.filesDir)
	return piagent.DeliverRemote(ctx, observeCtx, m.pool, id, req)
}
