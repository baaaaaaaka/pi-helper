package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/skills"
	"github.com/spf13/cobra"
)

func (o *rootOptions) historySkills(ctx context.Context, cmd *cobra.Command, home string) (err error) {
	path, err := o.path()
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	mgr, err := skills.NewManager(skills.ManagerOptions{ConfigDir: filepath.Dir(path), HomeDir: home, Out: out})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, mgr.Store.Close()) }()
	return runSkillsTextMenu(ctx, mgr, cmd.InOrStdin(), out)
}

type skillsMenu struct {
	manager *skills.Manager
	in      *bufio.Scanner
	out     io.Writer
}

const skillsMenuPrompt = "\nSkills\n1. List\n2. Add source\n3. Sync all\n4. Remove source\n5. Push local edits\n6. Back to TUI\nChoose: "

func runSkillsTextMenu(ctx context.Context, mgr *skills.Manager, in io.Reader, out io.Writer) error {
	menu := skillsMenu{manager: mgr, in: bufio.NewScanner(in), out: out}
	const maxMenuChoices = 100_000
	for range maxMenuChoices {
		if err := ctx.Err(); err != nil {
			return err
		}
		choice, err := menu.prompt(skillsMenuPrompt)
		if err != nil || choice == "6" || choice == "back" || choice == "b" || choice == "q" || choice == "" {
			return err
		}
		if err := menu.choose(ctx, choice); err != nil {
			return err
		}
	}
	return errors.New("skills menu action limit reached")
}

func (m skillsMenu) prompt(label string) (string, error) {
	if _, err := fmt.Fprint(m.out, label); err != nil {
		return "", err
	}
	if !m.in.Scan() {
		return "", m.in.Err()
	}
	return strings.TrimSpace(m.in.Text()), nil
}

func (m skillsMenu) confirm(label string) (bool, error) {
	response, err := m.prompt(label + " [y/N] ")
	if err != nil {
		return false, err
	}
	switch strings.ToLower(response) {
	case "y", "yes":
		return true, nil
	case "", "n", "no":
		return false, nil
	default:
		return false, errors.New("expected yes or no")
	}
}

func (m skillsMenu) choose(ctx context.Context, choice string) error {
	switch choice {
	case "1", "list", "l":
		entries, err := m.manager.List(ctx)
		if err != nil {
			return err
		}
		printSkillEntries(m.out, entries)
		return nil
	case "2", "add", "a":
		return m.add(ctx)
	case "3", "sync", "s":
		return m.sync(ctx)
	case "4", "remove", "rm", "r":
		return m.remove(ctx)
	case "5", "push", "p":
		return m.push(ctx)
	default:
		_, err := fmt.Fprintln(m.out, "Unknown choice.")
		return err
	}
}

func (m skillsMenu) add(ctx context.Context) error {
	url, err := m.prompt("GitHub/GitLab/git URL: ")
	if err != nil || url == "" {
		return err
	}
	source, result, err := m.manager.Add(ctx, url, skills.AddOptions{})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(m.out, "Installed %d skill(s) from %s\n", len(result.Installed), source.Name)
	return err
}

func (m skillsMenu) sync(ctx context.Context) error {
	results, err := m.manager.Sync(ctx, skills.SyncOptions{All: true})
	for _, result := range results {
		var writeErr error
		if result.Error != nil {
			_, writeErr = fmt.Fprintf(m.out, "%s: %v\n", result.Source.Name, result.Error)
		} else {
			_, writeErr = fmt.Fprintf(m.out, "%s: synced %d skill(s)\n", result.Source.Name, len(result.Installed))
		}
		if writeErr != nil {
			return errors.Join(err, writeErr)
		}
	}
	return err
}

func (m skillsMenu) remove(ctx context.Context) error {
	name, err := m.prompt("Source name: ")
	if err != nil || name == "" {
		return err
	}
	ok, err := m.confirm("Remove this subscription and managed installed skills?")
	if err != nil || !ok {
		return err
	}
	source, err := m.manager.Remove(ctx, name)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(m.out, "Removed %s\n", source.Name)
	return err
}

func (m skillsMenu) push(ctx context.Context) error {
	changes, err := m.manager.LocalChanges(ctx, "")
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		_, err := fmt.Fprintln(m.out, "No local skill changes to push.")
		return err
	}
	grouped := groupSkillChangesBySource(changes)
	for _, sourceID := range sortedChangeSourceIDs(grouped) {
		if err := m.pushSource(ctx, grouped[sourceID]); err != nil {
			return err
		}
	}
	return nil
}

func (m skillsMenu) pushSource(ctx context.Context, changes []skills.LocalChange) error {
	source := changes[0].Source
	if _, err := fmt.Fprintf(m.out, "\nSource %s (%s)\n", source.Name, skills.RedactURLSecrets(source.RemoteURL)); err != nil {
		return err
	}
	var confirmed []skills.LocalChange
	for _, change := range changes {
		printSkillChange(m.out, change)
		ok, err := m.confirm("Include this change?")
		if err != nil {
			return err
		}
		if ok {
			confirmed = append(confirmed, change)
		}
	}
	if len(confirmed) == 0 {
		_, err := fmt.Fprintf(m.out, "Skipped %s\n", source.Name)
		return err
	}
	_, err := skills.PushConfirmedLocalChanges(ctx, m.manager, source, confirmed, skills.PushLocalChangesOptions{
		Out: m.out,
		ConfirmCommit: func(skills.Source, string) (bool, error) {
			return m.confirm("Create commit and push these confirmed changes?")
		},
		ConfirmPush: func(skills.Source, string) (bool, error) {
			return m.confirm("Push now?")
		},
	})
	return err
}

func printSkillEntries(out io.Writer, entries []skills.StatusEntry) {
	if len(entries) == 0 {
		_, _ = fmt.Fprintln(out, "No skill subscriptions.")
		return
	}
	for _, entry := range entries {
		state := entry.State.Status
		if state == "" {
			state = skills.StatusReady
		}
		auto := "auto-sync off"
		if entry.Source.AutoSync {
			auto = "auto-sync on"
		}
		_, _ = fmt.Fprintf(out, "%s  %s  %s  target %s\n", entry.Source.Name, state, auto, firstNonEmptyString(entry.Source.TargetKind, skills.TargetAgents))
		_, _ = fmt.Fprintf(out, "  %s", skills.RedactURLSecrets(entry.Source.RemoteURL))
		if entry.Source.Ref != "" {
			_, _ = fmt.Fprintf(out, " @ %s", entry.Source.Ref)
		}
		if entry.Source.Path != "" {
			_, _ = fmt.Fprintf(out, " path %s", entry.Source.Path)
		}
		_, _ = fmt.Fprintln(out)
		for _, skill := range entry.State.InstalledSkills {
			_, _ = fmt.Fprintf(out, "  - %s -> %s\n", skill.Name, skill.TargetPath)
		}
		if entry.State.LastError != "" {
			_, _ = fmt.Fprintf(out, "  error: %s\n", entry.State.LastError)
		}
	}
}

func groupSkillChangesBySource(changes []skills.LocalChange) map[string][]skills.LocalChange {
	grouped := map[string][]skills.LocalChange{}
	for _, change := range changes {
		grouped[change.Source.ID] = append(grouped[change.Source.ID], change)
	}
	for id := range grouped {
		sort.Slice(grouped[id], func(i, j int) bool {
			if grouped[id][i].Skill.ExportName != grouped[id][j].Skill.ExportName {
				return grouped[id][i].Skill.ExportName < grouped[id][j].Skill.ExportName
			}
			return grouped[id][i].RelPath < grouped[id][j].RelPath
		})
	}
	return grouped
}

func sortedChangeSourceIDs(grouped map[string][]skills.LocalChange) []string {
	ids := make([]string, 0, len(grouped))
	for id := range grouped {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return grouped[ids[i]][0].Source.Name < grouped[ids[j]][0].Source.Name
	})
	return ids
}

func printSkillChange(out io.Writer, change skills.LocalChange) {
	_, _ = fmt.Fprintf(out, "\n%s %s\n", strings.ToUpper(string(change.Kind)), change.SourcePath)
	if change.OldSHA256 != "" && (change.NewSHA256 == "" || change.NewSHA256 != change.OldSHA256) {
		_, _ = fmt.Fprintf(out, "  old: %s\n", shortSHA(change.OldSHA256))
	}
	if change.NewSHA256 != "" && change.NewSHA256 != change.OldSHA256 {
		_, _ = fmt.Fprintf(out, "  new: %s", shortSHA(change.NewSHA256))
		if change.Size > 0 {
			_, _ = fmt.Fprintf(out, " (%d bytes)", change.Size)
		}
		_, _ = fmt.Fprintln(out)
	}
	if change.OldMode != change.NewMode {
		if change.OldMode == 0 {
			_, _ = fmt.Fprintf(out, "  mode: %s\n", skillModeString(change.NewMode))
		} else if change.NewMode == 0 {
			_, _ = fmt.Fprintf(out, "  mode: %s -> deleted\n", skillModeString(change.OldMode))
		} else {
			_, _ = fmt.Fprintf(out, "  mode: %s -> %s\n", skillModeString(change.OldMode), skillModeString(change.NewMode))
		}
	}
}

func skillModeString(mode uint32) string {
	if mode == 0 {
		return "unknown"
	}
	return fmt.Sprintf("%06o", mode)
}

func shortSHA(v string) string {
	v = strings.TrimSpace(v)
	if len(v) <= 12 {
		return v
	}
	return v[:12]
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
