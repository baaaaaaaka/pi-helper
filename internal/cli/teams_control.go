package cli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/spf13/cobra"
)

func newTeamsControlCmd() *cobra.Command {
	var printOnly, recreate, yes bool
	cmd := &cobra.Command{
		Use: "control", Short: "Show or recreate this machine's Teams control chat", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if printOnly && recreate {
				return fmt.Errorf("use only one of --no-create/--print or --recreate")
			}
			if recreate {
				if !yes {
					return fmt.Errorf("recreating the control chat creates a new Teams chat and sends messages; rerun with --yes")
				}
				return submitTeamsCLIRequest(cmd, engine.CLIRequest{Op: engine.CLIRecreateControl})
			}
			return printTeamsControlChat(cmd)
		},
	}
	cmd.Flags().BoolVar(&recreate, "recreate", false, "Create a fresh meeting-based control chat and switch the helper to it")
	cmd.Flags().BoolVar(&yes, "yes", false, "Confirm that --recreate may create a Teams chat and send messages")
	cmd.Flags().BoolVar(&printOnly, "print", false, "Print the control chat (the default)")
	cmd.Flags().BoolVar(&printOnly, "no-create", false, "Print the control chat (the default)")
	_ = cmd.Flags().MarkHidden("print")
	_ = cmd.Flags().MarkHidden("no-create")
	return cmd
}

func printTeamsControlChat(cmd *cobra.Command) error {
	chat, err := teamsStoredControlChat()
	if err != nil {
		return err
	}
	if chat.ExtChatID == "" {
		return writeLine(cmd, "Teams control chat: none yet (the helper creates it when it first starts: `pih teams run`)")
	}
	return writeLine(cmd, "Teams control chat\nTitle: %s\nLink: %s\nSend `help` in the control chat for its commands.", chat.Title, chat.ExtURL)
}

func teamsStoredControlChat() (chat store.Conversation, err error) {
	_, cfg, err := teamsStatusPaths()
	if err != nil || cfg == nil {
		return chat, err
	}
	info, err := lease.Read(cfg.Anchor)
	if err != nil {
		return chat, err
	}
	if info.Live(time.Now(), lease.ProductionStale) {
		snap, err := app.ReadSnapshot(cfg.SnapshotPath())
		if errors.Is(err, os.ErrNotExist) {
			return chat, nil
		}
		if err == nil && currentTeamsSnapshot(snap, info, cfg.Domain) {
			chat.ExtChatID, chat.Title, chat.ExtURL = snap.Teams.ControlID, snap.Teams.ControlTitle, snap.Teams.ControlURL
		}
		return chat, err
	}
	st, err := openTeamsStatusStore(info)
	if err != nil || st == nil {
		return chat, err
	}
	defer func() { err = errors.Join(err, st.Close()) }()
	chat, _, err = st.BoundControlConversation()
	return chat, err
}

func openTeamsStatusStore(info lease.Info) (*store.Store, error) {
	if info.DB == "" {
		return nil, nil
	}
	host, _, err := daemonIdentity()
	if err != nil {
		return nil, err
	}
	if !info.Readable(host) {
		return nil, nil
	}
	if _, err := os.Stat(info.DB); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return store.OpenWith(info.DB, store.Options{ReadOnly: true})
}
