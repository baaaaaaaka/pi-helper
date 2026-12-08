package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/spf13/cobra"
)

const (
	teamsStopWait = 75 * time.Second
	teamsStopPoll = 500 * time.Millisecond
)

func newTeamsStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the Teams helper on all machines until `pih teams start`",
		Long: "Stop the Teams helper on all machines that share this state directory, until `pih teams start`.\n\n" +
			"It creates the kill-switch file DISABLED next to the helper's store. The running helper stops at its next " +
			"heartbeat (within 30 s); helpers standing by and services on every machine stay idle and do not read Teams. " +
			"Messages sent meanwhile are read when the helper starts again. Running it again changes nothing.\n\n" +
			"`pih teams service stop` stops only this machine's service: a helper on another machine may then take over.",
		Args: cobra.NoArgs, RunE: teamsStop,
	}
}

func newTeamsPauseCmd() *cobra.Command {
	return &cobra.Command{Use: "pause [reason]", Short: "Alias of `pih teams stop`", Hidden: true, Args: cobra.ArbitraryArgs, RunE: teamsStop}
}

func newTeamsStartCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use: "start", Short: "Start the Teams helper again after `pih teams stop`",
		Args: cobra.NoArgs, RunE: o.teamsStart,
	}
}

func newTeamsResumeCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{Use: "resume", Short: "Alias of `pih teams start`", Hidden: true, Args: cobra.NoArgs, RunE: o.teamsStart}
}

func teamsStopDescription(anchor string) (string, error) {
	dir := filepath.Dir(anchor)
	rec, ok, err := store.ReadStop(dir)
	if err != nil || !ok {
		return "", err
	}
	return rec.Describe(store.DisabledPath(dir)), nil
}

func teamsStop(cmd *cobra.Command, _ []string) error {
	if err := rejectTeamsChildManagement("stop the Teams helper", "shutdown"); err != nil {
		return err
	}
	cfg, err := configuredTeams()
	if err != nil {
		return err
	}
	host, _, err := daemonIdentity()
	if err != nil {
		return err
	}
	return stopTeams(cmd, cfg.Anchor, store.StopRecord{Source: store.StopByCLI, Host: host, At: time.Now()})
}

func stopTeams(cmd *cobra.Command, anchor string, rec store.StopRecord) error {
	dir := filepath.Dir(anchor)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := lease.Read(anchor)
	if err != nil {
		return err
	}
	created, err := store.WriteStop(dir, rec)
	if err != nil {
		return fmt.Errorf("stop the Teams helper: %w", err)
	}
	if !created {
		desc, err := teamsStopDescription(anchor)
		if err != nil {
			return err
		}
		return writeLine(cmd, "Already stopped; nothing changed.\n%s", desc)
	}
	if err := writeLine(cmd, "Stopping the Teams helper on all machines (created %s).", store.DisabledPath(dir)); err != nil {
		return err
	}
	if err := teamsStopOwnerOutcome(cmd, anchor, info, rec.At); err != nil {
		return err
	}
	return writeLine(cmd, "Helpers standing by and services on every machine stay idle and do not read Teams. Messages sent meanwhile are read when the helper starts again.\nTo start it again: pih teams start")
}

func teamsStopOwnerOutcome(cmd *cobra.Command, anchor string, in lease.Info, now time.Time) error {
	if !in.Live(now, lease.ProductionStale) {
		return writeLine(cmd, "No helper was running.")
	}
	who := fmt.Sprintf("%s (pid %d)", teamsOwnerHost(in), in.Head.PID)
	if err := writeLine(cmd, "Waiting for the helper on %s to stop...", who); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), teamsStopWait)
	defer cancel()
	tick := time.NewTicker(teamsStopPoll)
	defer tick.Stop()
	stopped, err := waitTeamsOwnerRelease(ctx, anchor, in.HeadGen, tick.C)
	switch {
	case err != nil:
		return err
	case stopped:
		return writeLine(cmd, "The helper on %s stopped.", who)
	default:
		return writeLine(cmd, "The helper on %s has not stopped yet; it stops at its next heartbeat. Check with `pih teams status`.", who)
	}
}

func waitTeamsOwnerRelease(ctx context.Context, anchor string, generation int64, ticks <-chan time.Time) (bool, error) {
	for {
		info, err := lease.Read(anchor)
		if err != nil {
			return false, err
		}
		if info.HeadGen != generation || !info.HeadOK || info.Head.State == lease.Released {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, nil
		case <-ticks:
		}
	}
}

func (o *rootOptions) teamsStart(cmd *cobra.Command, _ []string) error {
	cfg, err := configuredTeams()
	if err != nil {
		return err
	}
	if err := startTeams(cmd, cfg.Anchor); err != nil {
		return err
	}
	return o.teamsStartPickup(cmd, cfg.Anchor)
}

func startTeams(cmd *cobra.Command, anchor string) error {
	desc, err := teamsStopDescription(anchor)
	if err != nil {
		return err
	}
	dir := filepath.Dir(anchor)
	removed, err := store.RemoveStop(dir)
	if err != nil {
		return fmt.Errorf("start the Teams helper: %w", err)
	}
	if !removed {
		return writeLine(cmd, "The Teams helper was not stopped; nothing to remove.")
	}
	desc = strings.TrimSuffix(strings.TrimSuffix(desc, " Start again with `pih teams start`."), ".")
	return writeLine(cmd, "Started the Teams helper again on all machines (it was: %s; removed %s).", desc, store.DisabledPath(dir))
}

func (o *rootOptions) teamsStartPickup(cmd *cobra.Command, anchor string) error {
	if handled, err := o.teamsStartService(cmd); handled || err != nil {
		return err
	}
	info, err := lease.Read(anchor)
	if err != nil {
		return err
	}
	last := ""
	if info.HeadOK {
		host := teamsOwnerHost(info)
		if info.Live(time.Now(), lease.ProductionStale) {
			return writeLine(cmd, "The helper on %s is running; it resumes within a minute.", host)
		}
		last = " (the last one ran on " + host + ")"
	}
	return writeLine(cmd, "No Teams service is installed on this machine. A helper standing by on any machine%s resumes within a minute; if none is, run `pih teams run`, or install the service with `pih teams service install`.", last)
}

func teamsOwnerHost(info lease.Info) string {
	if info.Head.Host == "" {
		return "unknown host"
	}
	return info.Head.Host
}
