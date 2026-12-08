package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/spf13/cobra"
)

func newTeamsCmd(o *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "teams",
		Short: "Run the Microsoft Teams bridge",
		Long:  "Run the Microsoft Teams bridge for Pi helper control and work chats. Status, doctor and control commands are local and read-only unless their help says otherwise.",
	}
	run := &cobra.Command{Use: "run", Short: "Poll Teams chats and route session messages to Pi", Args: cobra.NoArgs, RunE: o.runDaemon}
	run.Aliases = []string{"listen"}
	cmd.AddCommand(
		&cobra.Command{Use: "setup", Short: "Show the safe setup checklist for Teams mode", Args: cobra.NoArgs, RunE: o.teamsSetup},
		o.teamsAuthCmd(), newTeamsDoctorCmd(o), o.teamsServiceCmd(),
		run, newTeamsReadCmd(o.withTeamsReader), newTeamsSearchCmd(o.withTeamsReader), newTeamsFetchCmd(o.withTeamsReader),
		&cobra.Command{Use: "status", Short: "Show local Teams bridge state", Args: cobra.NoArgs, RunE: o.teamsStatus},
		pending("control", "Show or recreate this machine's Teams control chat", "daemon mailbox (M24)"),
		pending("chat", "Manage Teams chats", "daemon mailbox (M24)"),
		pending("send-file", "Send a local file to Teams", "daemon mailbox (M24)"),

		pendingGroup("workflow", "Configure optional Teams Workflow notification cards", "daemon mailbox (M24)", "enable", "disable", "status", "test"),
		pendingGroup("path", "Inspect or configure the PATH exposed to Teams-launched Pi", "daemon configuration (M24)", "status", "mode", "explicit", "shell"),
		&cobra.Command{Use: "start", Aliases: []string{"resume"}, Short: "Start the Teams helper again after `pih teams stop`", Args: cobra.NoArgs, RunE: teamsStart},
		&cobra.Command{Use: "stop", Aliases: []string{"pause"}, Short: "Stop the Teams helper on all machines until `pih teams start`", Args: cobra.NoArgs, RunE: teamsStop},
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
		teamsTokenAction("read-status", "Show the local Teams read sign-in state (never the token)", chteams.ResolveReadAuthConfig, tokenStatus),
		teamsTokenAction("logout", "Remove the local Teams token cache", chteams.ResolveAuthConfig, tokenLogout, "full-logout"),
		teamsTokenAction("read-logout", "Remove the local Teams read token cache", chteams.ResolveReadAuthConfig, tokenLogout),
	)
	return login
}

func (o *rootOptions) teamsLogin(name string, resolve teamsAuthResolver) *cobra.Command {
	return &cobra.Command{Use: name, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := resolve("")
		if err != nil {
			return err
		}
		return o.withRoutedHTTP(cmd.Context(), func(client *http.Client) error {
			return chteams.DeviceLogin(cmd.Context(), cfg, client, cmd.OutOrStdout())
		})
	}}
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
	token, err := chteams.ReadTokenCache(cfg.Cache)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	status := "not logged in"
	if token.RefreshToken != "" || token.AccessToken != "" {
		status = "logged in"
	}
	return writeLine(cmd, "Teams auth: %s", status)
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
		var missing *channel.AuthRequired
		if errors.As(err, &missing) {
			return writeLine(cmd, "Not ready: %v", err)
		}
		return err
	}
	read, err := chteams.ResolveReadAuthConfig("")
	if err != nil {
		return err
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
			return o.withRoutedHTTP(cmd.Context(), func(client *http.Client) error {
				return teamsLiveDoctor(cmd, cfg, client)
			})
		}}
	cmd.Flags().BoolVar(&live, "live", false, "Verify Microsoft Graph access")
	return cmd
}

func teamsLiveDoctor(cmd *cobra.Command, cfg chteams.AuthConfig, client *http.Client) (err error) {
	auth := chteams.NewDelegatedAuth(cfg, client)
	api, err := chteams.New(chteams.Config{Tokens: auth, HTTP: client})
	if err != nil {
		return errors.Join(err, auth.Close())
	}
	defer func() { err = errors.Join(err, api.Close()) }()
	id, _, err := api.Owner(cmd.Context())
	if err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("Microsoft Graph returned an empty user ID")
	}
	return writeLine(cmd, "Microsoft Graph access: ready")
}
