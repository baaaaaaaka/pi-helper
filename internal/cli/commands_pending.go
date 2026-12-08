package cli

import "github.com/spf13/cobra"

func pendingGroup(use, short, component string, names ...string) *cobra.Command {
	cmd := &cobra.Command{Use: use, Short: short}
	for _, name := range names {
		cmd.AddCommand(pending(name, "", component))
	}
	return cmd
}

func newHistoryCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "history", Short: "Inspect Pi history"}
	cmd.AddCommand(
		pending("tui", "Browse history in a terminal UI", "history TUI (M17)"),
		pending("list", "List discovered projects and sessions as JSON", "history index (M17)"),
		pending("show <session-id>", "Print full history for a session", "history index (M17)"),
		pending("open <session-id>", "Open a session in Pi", "session attach (M24)"),
	)
	return cmd
}

func newSkillsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "skills", Short: "Manage Pi skill subscriptions"}
	cmd.AddCommand(
		pending("add <github/gitlab/git-url>", "Install skills from a git source and keep them updated", "skills (M23)"),
		pending("doctor [name]", "Check local skill subscription state", "skills (M23)"),
		pending("install-builtin [name]", "Install bundled skills into the user agents skills directory", "skills (M23)"),
		pending("list", "List skill subscriptions", "skills (M23)"),
		pending("push [name]", "Push local edits to subscribed skill sources with per-change confirmation", "skills (M23)"),
		pending("remove <name>", "Remove a skill subscription and its managed installed skills", "skills (M23)"),
		pending("sync [name]", "Sync one skill source, or all sources when no name is given", "skills (M23)"),
	)
	return cmd
}
