package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
	"github.com/spf13/cobra"
)

func newTeamsCmd(o *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "teams",
		Short: "Run the Microsoft Teams bridge",
		Long:  "Run the Microsoft Teams bridge for Pi helper control and work chats. Status, doctor and control commands are local and read-only unless their help says otherwise.",
	}
	run := &cobra.Command{Use: "run", Short: "Poll Teams chats and route session messages to Pi", Args: cobra.NoArgs, RunE: o.runTeams}
	run.Aliases = []string{"listen"}
	run.Flags().Duration("interval", 5*time.Second, "Polling interval (the control chat and active chats; idle chats are read less often)")
	run.Flags().Bool("machine-registry", false, "Enable the pih machine registry and delegation inbox")
	run.Flags().Bool("once", false, "Poll once, finish the work that brings in, and exit")
	cmd.AddCommand(
		&cobra.Command{Use: "setup", Short: "Show the safe setup checklist for Teams mode", Args: cobra.NoArgs, RunE: o.teamsSetup},
		o.teamsAuthCmd(), newTeamsDoctorCmd(o), newTeamsServiceCmd(o),
		run, newTeamsReadCmd(o.withTeamsReader), newTeamsSearchCmd(o.withTeamsReader), newTeamsFetchCmd(o.withTeamsReader),
		&cobra.Command{Use: "status", Short: "Show local Teams bridge state", Args: cobra.NoArgs, RunE: o.teamsStatus},
		newTeamsControlCmd(),
		newTeamsChatCmd(),
		newTeamsSendFileCmd(),

		newTeamsWorkflowCmd(o),
		newTeamsPathCmd(o),
		newTeamsStartCmd(o), newTeamsStopCmd(), newTeamsResumeCmd(o), newTeamsPauseCmd(),
	)
	return cmd
}

func (o *rootOptions) teamsSetup(cmd *cobra.Command, _ []string) error {
	for _, line := range []string{
		"Teams setup checklist",
		"1. Configure your tenant and Teams Graph client IDs with `pih teams auth config --tenant-id <tenant-id> --read-client-id <read-client-id> --client-id <write-client-id>`.",
		"2. Run `pih teams auth read` and `pih teams auth full` in a foreground terminal when the read and write client IDs differ. If they match, run `pih teams auth full` once.",
		"3. Run `pih teams doctor --live` to verify Graph access for your account.",
		"4. Run `pih teams service doctor` to check the background service backend for this platform.",
		"5. Start the helper with `pih teams run`; where supported it installs and starts the background service, which keeps the helper running after the terminal closes. The helper creates this machine's control chat when it first starts.",
		"Local checks: `pih teams status`, `pih teams control`, `pih teams doctor`, `pih teams service status`.",
	} {
		if err := writeLine(cmd, "%s", line); err != nil {
			return err
		}
	}
	if !interactive(cmd) {
		return writeLine(cmd, "6. Run `pih teams setup` in a terminal to choose a default Pi model and reasoning effort.")
	}
	return o.withPi(cmd, func(r *cliRuntime) error {
		flow := r.setupFlow(cmd)
		flow.Inspect = func(ctx context.Context) (setup.Inventory, error) { return r.inventory(ctx, "teams-inspect") }
		return flow.TeamsDefault(cmd.Context(), terminal(cmd))
	})
}

func (o *rootOptions) withTeamsHTTP(ctx context.Context, work func(*http.Client) error) error {
	seam, err := testseam.Load(os.LookupEnv)
	if err != nil {
		return err
	}
	if seam != nil {
		return work(seam.Client(&http.Client{Timeout: requestLimit}))
	}
	return o.withRoutedHTTP(ctx, work)
}

type teamsAuthResolver func(string) (chteams.AuthConfig, error)

func (o *rootOptions) teamsAuthCmd() *cobra.Command {
	login := o.teamsLogin("auth", chteams.ResolveAuthConfig)
	login.Short = "Sign in to Microsoft Graph for Teams chat access"
	full := o.teamsLogin("login", chteams.ResolveAuthConfig)
	full.Short = "Sign in (the same as `pih teams auth`)"
	full.Aliases = []string{"full"}
	read := o.teamsLogin("read", chteams.ResolveReadAuthConfig)
	read.Short = "Sign in to Microsoft Graph for Teams reads"
	login.AddCommand(
		full, read, newTeamsAuthConfigCmd(),
		teamsTokenAction("status", "Show the local Teams sign-in state (never the token)", chteams.ResolveAuthConfig, tokenStatus, "full-status"),
		teamsTokenAction("read-status", "Show the local Teams read sign-in state (never the token)", chteams.ResolveReadAuthConfig, readTokenStatus),
		teamsTokenAction("logout", "Remove the local Teams token cache", chteams.ResolveAuthConfig, tokenLogout, "full-logout"),
		teamsTokenAction("read-logout", "Remove the local Teams read token cache", chteams.ResolveReadAuthConfig, tokenLogout),
	)
	return login
}

func (o *rootOptions) teamsLogin(name string, resolve teamsAuthResolver) *cobra.Command {
	var force bool
	cmd := &cobra.Command{Use: name, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := resolve("")
		if err != nil {
			return err
		}
		label := "Authenticated as"
		if name == "read" {
			label = "Authenticated read access as"
		}
		return o.withTeamsHTTP(cmd.Context(), func(client *http.Client) error {
			if tok, err := chteams.ReadTokenCache(cfg.Cache); force || err != nil || tok.RefreshToken == "" {
				if err := chteams.DeviceLogin(cmd.Context(), cfg, client, cmd.OutOrStdout()); err != nil {
					return err
				}
			}
			_, owner, err := teamsOwner(cmd.Context(), cfg, client)
			if err != nil {
				return err
			}
			return writeLine(cmd, "%s %s\nToken cache: %s", label, owner, cfg.Cache)
		})
	}}
	cmd.Flags().BoolVar(&force, "force", false, "Force a fresh device-code login")
	return cmd
}

func teamsTokenAction(name, short string, resolve teamsAuthResolver,
	action func(*cobra.Command, chteams.AuthConfig) error, aliases ...string) *cobra.Command {
	return &cobra.Command{Use: name, Short: short, Aliases: aliases, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := resolve("")
		if err != nil {
			return err
		}
		return action(cmd, cfg)
	}}
}

func tokenStatus(cmd *cobra.Command, cfg chteams.AuthConfig) error {
	return printTokenStatus(cmd, cfg, "Teams auth")
}

func readTokenStatus(cmd *cobra.Command, cfg chteams.AuthConfig) error {
	if err := printTokenStatus(cmd, cfg, "Teams read auth"); err != nil {
		return err
	}
	return writeLine(cmd, "Read token cache: %s", cfg.Cache)
}

func printTokenStatus(cmd *cobra.Command, cfg chteams.AuthConfig, label string) error {
	return writeLine(cmd, "%s: %s", label, teamsTokenCacheStatus(cfg.Cache, time.Now()))
}

func teamsTokenCacheStatus(path chteams.TokenLocation, now time.Time) string {
	tok, err := chteams.ReadTokenCache(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "not logged in (run `pih teams auth`)"
	case err != nil:
		return fmt.Sprintf("token cache unreadable (%v)", err)
	case tok.AccessToken == "" && tok.RefreshToken == "":
		return "not logged in (run `pih teams auth`)"
	}
	exp := time.Unix(tok.ExpiresAt, 0)
	switch {
	case tok.ExpiresAt > 0 && exp.After(now):
		return fmt.Sprintf("logged in (access token valid for %s)", exp.Sub(now).Round(time.Minute))
	case tok.RefreshToken != "":
		return "logged in (access token expired; refreshed at the next use)"
	}
	return "expired (run `pih teams auth`)"
}

func tokenLogout(cmd *cobra.Command, cfg chteams.AuthConfig) error {
	err := chteams.RemoveTokenCache(cmd.Context(), cfg.Cache)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeLine(cmd, "Removed Teams token cache.")
}

func newTeamsAuthConfigCmd() *cobra.Command {
	type setting struct{ flag, column, help string }
	settings := []setting{
		{"tenant-id", "tenant_id", "Microsoft Entra tenant id"},
		{"client-id", "client_id", "Public client id of the Teams Graph app"},
		{"read-client-id", "read_client_id", "Public client id for Teams Graph reads; defaults to --client-id"},
		{"scopes", "scopes", "Override the delegated Graph scopes"},
		{"read-scopes", "read_scopes", "Override the delegated Graph read scopes"},
	}
	cmd := &cobra.Command{Use: "config", Short: "Configure local Teams Graph tenant and client IDs", Args: cobra.NoArgs}
	values := make([]string, len(settings))
	for i, s := range settings {
		cmd.Flags().StringVar(&values[i], s.flag, "", s.help)
	}
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		set := make(map[string]string)
		for i, s := range settings {
			if cmd.Flags().Changed(s.flag) {
				set[s.column] = values[i]
			}
		}
		return writeTeamsAuthConfig(cmd, set)
	}
	return cmd
}

func writeTeamsAuthConfig(cmd *cobra.Command, set map[string]string) error {
	path, err := chteams.AuthConfigPath()
	if err != nil {
		return err
	}
	label := "Teams auth config"
	if len(set) > 0 {
		if err := chteams.UpdateAuthConfig(path, set); err != nil {
			return err
		}
		label = "Saved Teams auth config"
	}
	if err := writeLine(cmd, "%s: %s", label, path); err != nil {
		return err
	}
	cfg, err := chteams.ResolveAuthConfig("")
	if err != nil {
		return writeLine(cmd, "Not ready: %v", err)
	}
	read, err := chteams.ResolveReadAuthConfig("")
	if err != nil {
		return writeLine(cmd, "Not ready: %v", err)
	}
	readMode := "configured"
	if read.ClientID == cfg.ClientID {
		readMode = "using full client"
	}
	return writeLine(cmd, "Tenant ID: configured\nRead client ID: %s\nClient ID: configured\nScopes: %s", readMode, cfg.Scopes)
}

func newTeamsDoctorCmd(o *rootOptions) *cobra.Command {
	var live bool
	cmd := &cobra.Command{Use: "doctor", Short: "Check local Teams CLI configuration", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := chteams.ResolveAuthConfig("")
			if err != nil {
				return err
			}
			if !live {
				return tokenStatus(cmd, cfg)
			}
			return o.withTeamsHTTP(cmd.Context(), func(client *http.Client) error {
				return teamsLiveDoctor(cmd, cfg, client)
			})
		}}
	cmd.Flags().BoolVar(&live, "live", false, "Verify Microsoft Graph access")
	return cmd
}

func teamsLiveDoctor(cmd *cobra.Command, cfg chteams.AuthConfig, client *http.Client) (err error) {
	read, err := chteams.ResolveReadAuthConfig("")
	if err != nil {
		return err
	}
	auth := chteams.NewDelegatedAuth(cfg, client)
	config := chteams.Config{Tokens: auth, HTTP: client, TenantID: cfg.TenantID}
	if read.ClientID != cfg.ClientID {
		config.ReadTokens = chteams.NewDelegatedAuth(read, client)
		config.ReadFallback = true
	}
	api, err := chteams.New(config)
	if err != nil {
		return errors.Join(err, auth.Close())
	}
	defer func() { err = errors.Join(err, api.Close()) }()
	id, name, err := api.Owner(cmd.Context())
	if err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("Microsoft Graph returned an empty user ID")
	}
	if err := writeLine(cmd, "Graph auth: ok as %s", name); err != nil {
		return err
	}
	chat, err := teamsStoredControlChat()
	switch {
	case err != nil:
		return writeLine(cmd, "Graph chat read: skipped (%v)", err)
	case chat.ExtChatID == "":
		return writeLine(cmd, "Graph chat read: skipped (no control chat yet)")
	}
	if _, err := api.ReadBack(cmd.Context(), chat.ExtChatID, time.Now().Add(-time.Minute)); err != nil {
		return errors.Join(err, writeLine(cmd, "Graph chat read: failed (%v)", err))
	}
	return writeLine(cmd, "Graph chat read: ok")
}

func teamsOwner(ctx context.Context, cfg chteams.AuthConfig, client *http.Client) (id, name string, err error) {
	auth := chteams.NewDelegatedAuth(cfg, client)
	api, err := chteams.New(chteams.Config{Tokens: auth, HTTP: client, TenantID: cfg.TenantID})
	if err != nil {
		return "", "", errors.Join(err, auth.Close())
	}
	defer func() { err = errors.Join(err, api.Close()) }()
	return api.Owner(ctx)
}
