package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
	"github.com/spf13/cobra"
)

type delegateOptions struct {
	root                 *rootOptions
	http                 *http.Client
	ctx                  context.Context
	storePath            string
	stores               map[string]*delegation.WorkerDB
	routeStorePath       string
	registryCache        string
	jsonOutput           bool
	query                string
	candidateFile        string
	top                  int
	candidateToken       string
	newThreadToken       string
	threadToken          string
	taskFile             string
	sourceSession        string
	sourceTurn           string
	workspaceFingerprint string
	parentID             string
	path                 []string
	delegationID         string
	now                  func() time.Time
	loadCandidates       func(*delegateOptions) ([]delegation.Candidate, error)
	openRegistry         func(*delegateOptions) (*delegateRegistrySession, error)
}

func (opts *delegateOptions) storeScope() func() {
	opts.stores = map[string]*delegation.WorkerDB{}
	return func() {
		for _, db := range opts.stores {
			_ = db.Close()
		}
		opts.stores = nil
	}
}

func (opts *delegateOptions) openStore(path string) (*delegation.WorkerDB, func(), error) {
	path = filepath.Clean(path)
	if db := opts.stores[path]; db != nil {
		return db, func() {}, nil
	}
	db, err := delegation.OpenWorkerDB(path)
	if err != nil {
		return nil, nil, err
	}
	if opts.stores != nil {
		opts.stores[path] = db
		return db, func() {}, nil
	}
	return db, func() { _ = db.Close() }, nil
}

func newDelegateCmd(root *rootOptions) *cobra.Command {
	opts := &delegateOptions{root: root, now: time.Now}
	cmd := &cobra.Command{
		Use:   "delegate",
		Short: "Resolve and manage cross-machine agent delegation",
	}
	cmd.PersistentFlags().StringVar(&opts.storePath, "store", "", "Override local delegation state file")
	cmd.PersistentFlags().BoolVar(&opts.jsonOutput, "json", false, "Print JSON output")
	cmd.AddCommand(
		newDelegateResolveCmd(opts),
		newDelegateStartCmd(opts),
		newDelegateStatusCmd(opts),
	)
	return cmd
}

func newDelegateResolveCmd(opts *delegateOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "resolve",
		Short: "Resolve candidate machines for a natural-language delegation request",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.ctx = cmd.Context()
			defer opts.storeScope()()
			run := func() error {
				result, err := runDelegateResolve(opts)
				if err != nil {
					return err
				}
				return printDelegateJSON(cmd, opts, result)
			}
			if opts.candidateFile == "" && opts.openRegistry == nil {
				return opts.runWithTeams(run)
			}
			return run()
		},
	}
	cmd.Flags().StringVar(&opts.query, "query", "", "Natural-language delegation need")
	cmd.Flags().StringVar(&opts.candidateFile, "candidate-file", "", "JSON file containing resolver candidates")
	cmd.Flags().StringVar(&opts.registryCache, "registry-cache", "", "Override Teams machine registry cache file")
	cmd.Flags().StringVar(&opts.sourceSession, "source-session", "", "Source Pi session id for remote thread reuse")
	cmd.Flags().StringVar(&opts.workspaceFingerprint, "workspace-fingerprint", "", "Workspace or topic fingerprint for remote thread reuse")
	cmd.Flags().IntVar(&opts.top, "top", 50, "Recent registry messages to inspect")
	_ = cmd.MarkFlagRequired("query")
	return cmd
}

func newDelegateStartCmd(opts *delegateOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Create an idempotent delegation request",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.ctx = cmd.Context()
			defer opts.storeScope()()
			run := func() error {
				result, err := runDelegateStart(opts)
				if err != nil {
					return err
				}
				return printDelegateJSON(cmd, opts, result)
			}
			if opts.storePath == "" && opts.openRegistry == nil {
				return opts.runWithTeams(run)
			}
			return run()
		},
	}
	cmd.Flags().StringVar(&opts.candidateToken, "candidate-token", "", "Candidate token returned by delegate resolve")
	cmd.Flags().StringVar(&opts.newThreadToken, "new-thread-token", "", "New remote thread token returned by delegate resolve")
	cmd.Flags().StringVar(&opts.threadToken, "thread-token", "", "Reusable remote thread token returned by delegate resolve")
	cmd.Flags().StringVar(&opts.taskFile, "task-file", "", "JSON task spec file")
	cmd.Flags().StringVar(&opts.sourceSession, "source-session", "", "Source Pi session id")
	cmd.Flags().StringVar(&opts.sourceTurn, "source-turn", "", "Source Pi turn id")
	cmd.Flags().StringVar(&opts.workspaceFingerprint, "workspace-fingerprint", "", "Workspace or topic fingerprint for remote thread reuse")
	cmd.Flags().StringVar(&opts.parentID, "parent", "", "Parent delegation id")
	cmd.Flags().StringSliceVar(&opts.path, "path", nil, "Delegation path machine id; repeat or comma-separate")
	_ = cmd.MarkFlagRequired("candidate-token")
	_ = cmd.MarkFlagRequired("task-file")
	return cmd
}

func newDelegateStatusCmd(opts *delegateOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show a delegation state",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.ctx = cmd.Context()
			defer opts.storeScope()()
			run := func() error {
				result, err := runDelegateStatus(opts)
				if err != nil {
					return err
				}
				return printDelegateJSON(cmd, opts, result)
			}
			if opts.storePath == "" && opts.openRegistry == nil {
				return opts.runWithTeams(run)
			}
			return run()
		},
	}
	cmd.Flags().StringVar(&opts.delegationID, "id", "", "Delegation id")
	_ = cmd.MarkFlagRequired("id")
	return cmd
}

func printDelegateJSON(cmd *cobra.Command, opts *delegateOptions, value any) error {
	if !opts.jsonOutput {
		opts.jsonOutput = true
	}
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func (o *delegateOptions) context() context.Context {
	if o != nil && o.ctx != nil {
		return o.ctx
	}
	return context.Background()
}

func delegateStorePath(override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return override, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	state, err := app.StateDir(home)
	return filepath.Join(state, "delegation", "state.sqlite"), err
}

func delegateRegistryCachePath(override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return override, nil
	}
	base, err := os.UserCacheDir()
	return filepath.Join(base, "pih", "delegation", "registry.sqlite"), err
}

func (o *delegateOptions) runWithTeams(run func() error) error {
	return o.root.withTeamsHTTP(o.context(), func(client *http.Client) error {
		o.http = client
		defer func() { o.http = nil }()
		return run()
	})
}
