package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/history"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

const historyRefreshInterval = 30 * time.Second

type UpdateStatus struct {
	Supported, UpdateAvailable bool
	Error                      string
}

type AttachOptions struct {
	// Open starts or locates the host for the selected session. For a new
	// session it receives an empty identity and a working directory.
	Open   func(context.Context, session.SessionID, string, attach.Size) (attach.Link, error)
	Output io.Writer
}

// RunHistory browses a local catalog and attaches the controlling terminal when
// the user opens a session. Fork requests are returned for the caller.
func RunHistory(ctx context.Context, catalog *history.Catalog, opts Options, connection AttachOptions) (*Selection, attach.Reason, error) {
	opts.LoadProjects = catalog.Refresh
	opts.LoadInitialProjects = catalog.Initial
	opts.ReadPreview = catalog.Preview
	if opts.RefreshInterval == 0 {
		opts.RefreshInterval = historyRefreshInterval
	}
	if os.Getenv("NO_COLOR") != "" {
		opts.Monochrome = true
	}
	pick, err := selectHistory(ctx, catalog, opts)
	if err != nil || pick == nil || pick.Action == SelectionActionFork {
		return pick, "", err
	}
	reason, err := attachSelection(ctx, pick, connection, attach.RunTTY)
	return pick, reason, err
}

func selectHistory(parent context.Context, catalog *history.Catalog, opts Options) (*Selection, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	status := startStatus(ctx, opts)
	projects, err := catalog.Recent(ctx, normalizePathForCompare(opts.DefaultCwd))
	if err != nil && opts.Report != nil {
		opts.Report(err)
	}
	opts.InitialProjects = projects
	return selectSession(ctx, opts, status)
}

func attachSelection(ctx context.Context, pick *Selection, connection AttachOptions, run func(context.Context, func(context.Context, attach.Size) (attach.Link, error)) (attach.Reason, error)) (attach.Reason, error) {
	if connection.Open == nil {
		return "", errors.New("history attachment requires a host attachment function")
	}
	output := connection.Output
	if output == nil {
		output = os.Stderr
	}
	if _, err := fmt.Fprintln(output, "Starting/attaching Pi..."); err != nil {
		return "", err
	}
	return run(ctx, func(ctx context.Context, size attach.Size) (attach.Link, error) {
		id := pick.Session.Identity()
		if id.Path != "" {
			if err := history.VerifyIdentity(ctx, id); err != nil {
				return nil, err
			}
		}
		cwd := pick.Cwd
		if cwd == "" {
			cwd = pick.Session.ProjectPath
		}
		return connection.Open(ctx, id, cwd, size)
	})
}

func (o Options) readPreview(ctx context.Context, meta previewCacheMeta) (string, error) {
	if o.ReadPreview != nil {
		return o.ReadPreview(ctx, session.SessionID{Path: meta.path, HeaderID: meta.headerID}, meta.maxMessages)
	}
	return history.ReadSessionPreviewText(ctx, meta.path, meta.maxMessages, 0)
}
