package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

// v0.1.20's maintenance commands that create Teams chats or send to them
// (gap batch G). They act through the running helper
// (teams_newcore_clireq.go); the texts and flags are v0.1.20's.

func newTeamsChatCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "chat",
		Short: "Developer maintenance for Teams work chats",
		Long:  "Developer maintenance for Teams work chats. These commands may create Teams chats and send messages; they never delete old Teams chats. The running Teams helper carries them out.",
	}
	cmd.AddCommand(newTeamsChatRecreateCmd(), newTeamsChatPublishHistoryCmd())
	return cmd
}

func newTeamsChatRecreateCmd() *cobra.Command {
	var (
		yes         bool
		historyMode string
		activate    bool
	)
	cmd := &cobra.Command{
		Use:   "recreate <session-id|pi-session-id|teams-chat-id>",
		Short: "Create a fresh Teams work chat for an existing session",
		Long:  "Create a fresh meeting-based Teams work chat for an existing helper session and rebind it there. The old Teams chat is retained and receives a migration link; it is never deleted.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return fmt.Errorf("recreating a work chat creates a new Teams chat and sends messages; rerun with --yes")
			}
			historyMode = strings.ToLower(strings.TrimSpace(historyMode))
			if historyMode != "none" && historyMode != "full" {
				return fmt.Errorf("invalid --history %q: expected none or full", historyMode)
			}
			return submitTeamsCLIRequest(cmd, engine.CLIRequest{
				Op: engine.CLIRecreateChat, Selector: strings.TrimSpace(args[0]), History: historyMode == "full", Activate: activate,
			})
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Confirm that this may create a Teams chat, send messages, and publish history when requested")
	cmd.Flags().StringVar(&historyMode, "history", "none", "History to publish into the new chat: none or full")
	cmd.Flags().BoolVar(&activate, "activate", false, "Reactivate a held (quarantined) session while recreating its chat")
	return cmd
}

func newTeamsChatPublishHistoryCmd() *cobra.Command {
	var yes, full, force bool
	cmd := &cobra.Command{
		Use:   "publish-history <session-id|pi-session-id|teams-chat-id>",
		Short: "Publish complete local Pi history to a Teams work chat",
		Long:  "Publish the complete linked local Pi transcript to the selected session's current Teams chat. Normal runs are idempotent per target chat; --force deliberately creates a fresh replay namespace.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !full {
				return fmt.Errorf("publishing complete local history requires --full")
			}
			if !yes {
				return fmt.Errorf("publishing local history sends messages to Teams; rerun with --yes")
			}
			return submitTeamsCLIRequest(cmd, engine.CLIRequest{
				Op: engine.CLIPublishHistory, Selector: strings.TrimSpace(args[0]), Force: force,
			})
		},
	}
	cmd.Flags().BoolVar(&full, "full", false, "Publish the complete linked local Pi transcript")
	cmd.Flags().BoolVar(&force, "force", false, "Deliberately replay the full transcript even if this target chat was already published")
	cmd.Flags().BoolVar(&yes, "yes", false, "Confirm that this sends local Pi history to Teams")
	return cmd
}

// teamsDefaultUploadFolder is the OneDrive folder the helper uploads to
// (channel/teams adapter default, as in v0.1.20).
const teamsDefaultUploadFolder = "Microsoft Teams Chat Files"

func newTeamsSendFileCmd() *cobra.Command {
	var (
		sessionID, chatID, message, uploadFolder, outboundRoot string
		allowLocalPath, yes, verbose                           bool
	)
	cmd := &cobra.Command{
		Use:   "send-file <path>",
		Short: "Upload a local file to OneDrive and send it as a Teams attachment",
		Long:  "Upload a local file to OneDrive and send it as a Teams attachment in a work chat. Relative paths are read from the Teams outbound root (the directory `helper file` reads); other paths need --allow-local-path. The running Teams helper sends it.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := engine.CLIRequest{Op: engine.CLISendFile, Selector: strings.TrimSpace(sessionID),
				ChatID: strings.TrimSpace(chatID), Message: message}
			if err := validateTeamsFileTarget(target, yes, uploadFolder); err != nil {
				return err
			}
			cfg, err := configuredTeams()
			if err != nil {
				return err
			}
			root := strings.TrimSpace(outboundRoot)
			if root == "" {
				root = teamsOutboundRoot(cfg.Anchor)
			}
			src, err := resolveTeamsSendFilePath(args[0], root, allowLocalPath)
			if err != nil {
				if !allowLocalPath {
					return fmt.Errorf("%w (use --allow-local-path for an explicit local upload)", err)
				}
				return err
			}
			if !verbose {
				cmd.SetOut(&lineFilter{out: cmd.OutOrStdout(), drop: func(l string) bool {
					return strings.HasPrefix(l, "Teams message id: ")
				}})
			}
			target.File = src
			return submitTeamsCLIRequest(cmd, target)
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "Send to a known Teams session id")
	cmd.Flags().StringVar(&chatID, "chat-id", "", "Send to an explicit Teams chat id (a chat of this helper)")
	cmd.Flags().BoolVar(&allowLocalPath, "allow-local-path", false, "Allow uploading the explicit local path instead of the Teams outbound root")
	cmd.Flags().StringVar(&message, "message", "", "Message text to send with the attachment")
	cmd.Flags().StringVar(&uploadFolder, "upload-folder", teamsDefaultUploadFolder, "OneDrive folder to upload into (only the default is supported)")
	cmd.Flags().StringVar(&outboundRoot, "outbound-root", "", "Root directory for relative upload paths")
	cmd.Flags().BoolVar(&yes, "yes", false, "Allow an explicit --chat-id target")
	cmd.Flags().BoolVar(&verbose, "verbose", false, "Print the Teams message id after the upload")
	return cmd
}

func validateTeamsFileTarget(target engine.CLIRequest, yes bool, uploadFolder string) error {
	switch {
	case target.ChatID != "" && !yes:
		return fmt.Errorf("refusing explicit --chat-id without --yes; prefer --session to avoid sending a file to the wrong Teams chat")
	case target.ChatID != "" && target.Selector != "":
		return fmt.Errorf("use only one of --chat-id or --session")
	case target.ChatID == "" && target.Selector == "":
		return fmt.Errorf("choose a target with --session or --chat-id")
	}
	if f := strings.TrimSpace(uploadFolder); f != "" && f != teamsDefaultUploadFolder {
		return fmt.Errorf("--upload-folder is not supported by this version; files are uploaded to %q", teamsDefaultUploadFolder)
	}
	return nil
}

// teamsOutboundRoot is the helper's outbound root next to its store (the
// engine's FilesDir/outbound).
func teamsOutboundRoot(anchor string) string {
	return filepath.Join(filepath.Dir(anchor), "core-files", "outbound")
}

// resolveTeamsSendFilePath is v0.1.20's resolveOutboundPath: a relative
// path under the outbound root, or any path with --allow-local-path; the
// file must be a regular file, not a symlink.
func resolveTeamsSendFilePath(path, root string, allowAny bool) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("file path is required")
	}
	var resolved string
	switch {
	case allowAny:
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		resolved = abs
	case filepath.IsAbs(path):
		return "", fmt.Errorf("absolute paths require --allow-local-path")
	default:
		var err error
		resolved, err = teamsRelativeUploadPath(root, path)
		if err != nil {
			return "", err
		}
	}
	info, err := os.Lstat(resolved)
	if err != nil {
		return "", fmt.Errorf("open Teams upload file: %s: no such file", filepath.Base(resolved))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing to upload symlink: %s", filepath.Base(resolved))
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("refusing to upload non-regular file: %s", filepath.Base(resolved))
	}
	return resolved, nil
}

func teamsRelativeUploadPath(root, path string) (string, error) {
	clean := filepath.Clean(path)
	if clean == "." || !filepath.IsLocal(clean) {
		return "", fmt.Errorf("path must stay under Teams outbound root")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	resolved := filepath.Join(rootAbs, clean)
	real, err := filepath.EvalSymlinks(resolved)
	if err != nil {
		// Preserve the final Lstat error for a missing path or dangling link.
		return resolved, nil
	}
	realRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", fmt.Errorf("path must stay under Teams outbound root")
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("path must stay under Teams outbound root")
	}
	return resolved, nil
}

// copyTeamsSendFile copies the file into the request's directory, so the
// helper (possibly on another host of a shared home) reads what the
// command checked.
const teamsUploadLimit = 250 << 20 // The owner accepts at most one artifact of this size.

func copyTeamsSendFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("read Teams upload file: %w", err)
	}
	defer func() { err = errors.Join(err, in.Close()) }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	n, err := io.Copy(out, io.LimitReader(in, teamsUploadLimit+1))
	if err != nil {
		return fmt.Errorf("read Teams upload file: %w", err)
	}
	if n > teamsUploadLimit {
		return fmt.Errorf("Teams upload file exceeds %d bytes", teamsUploadLimit)
	}
	return nil
}

// lineFilter drops the lines drop selects from what it writes.
type lineFilter struct {
	out  io.Writer
	drop func(string) bool
}

func (f *lineFilter) Write(p []byte) (int, error) {
	for _, l := range strings.SplitAfter(string(p), "\n") {
		if l == "" || f.drop(strings.TrimSuffix(l, "\n")) {
			continue
		}
		if _, err := io.WriteString(f.out, l); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}
