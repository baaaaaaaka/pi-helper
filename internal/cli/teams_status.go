package cli

import (
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
	"github.com/baaaaaaaka/pi-helper/internal/update/self"
	"github.com/spf13/cobra"
)

func (o *rootOptions) teamsStatus(cmd *cobra.Command, _ []string) error {
	_, cfg, err := teamsStatusPaths()
	if err != nil {
		return writeLine(cmd, "Auth: not ready (%v)", err)
	}
	if cfg == nil {
		return writeLine(cmd, "Teams is not configured.")
	}
	desc, err := teamsStopDescription(cfg.Anchor)
	if err != nil {
		return err
	}
	if desc != "" {
		return writeLine(cmd, "%s", desc)
	}
	info, err := lease.Read(cfg.Anchor)
	if err != nil {
		return err
	}
	snap, err := app.ReadSnapshot(cfg.SnapshotPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	now := time.Now()
	live := info.Live(now, lease.ProductionStale)
	if err := o.writeTeamsVersions(cmd, info, now); err != nil {
		return err
	}
	if err := writeLine(cmd, "%s\n%s", teamsStatusOwner(info, now), teamsStatusPoll(snap, info, now)); err != nil {
		return err
	}
	if live {
		if !currentTeamsSnapshot(snap, info, cfg.Domain) {
			return writeLine(cmd, "Store details: waiting for the helper to publish its status")
		}
		return writeTeamsDetails(cmd, snap.Teams, snap.Workflow.Enabled)
	}
	return writeInactiveTeamsCounts(cmd, info, snap)
}

func (o *rootOptions) writeTeamsVersions(cmd *cobra.Command, info lease.Info, now time.Time) error {
	runtimes, err := o.runtimeStore()
	if err != nil {
		return err
	}
	installed := buildVersion()
	target, err := currentRuntime(cmd.Context(), runtimes, runtime.GOARCH)
	switch {
	case err == nil:
		installed = target.Version
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err := writeLine(cmd, "Installed version: %s", installed); err != nil {
		return err
	}
	if !info.Live(now, lease.ProductionStale) {
		return nil
	}
	running := teamsOwnerVersion(info, runtimes)
	if err := writeLine(cmd, "Running version: %s", running); err != nil {
		return err
	}
	if running != "unknown" && running != installed {
		return writeLine(cmd, "Pending version: %s installed, not running yet (the running helper switches to it when it restarts)", installed)
	}
	return nil
}

func teamsOwnerVersion(info lease.Info, runtimes self.Store) string {
	if runtime.GOOS != "linux" || info.Head.PID <= 0 {
		return "unknown"
	}
	host, _, err := daemonIdentity()
	if err != nil || !strings.EqualFold(host, info.Head.Host) {
		return "unknown"
	}
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "unknown"
	}
	boot := strings.TrimSpace(string(raw))
	if info.HeadGone(host, boot) || info.Head.Boot != boot || info.Head.PIDNS != lease.Local(host, boot).PIDNS {
		return "unknown"
	}
	path := fmt.Sprintf("/proc/%d/exe", info.Head.PID)
	target, err := os.Readlink(path)
	if err != nil {
		return "unknown"
	}
	if v := filepath.Base(filepath.Dir(target)); self.VersionPath(runtimes.Root, v, runtimes.GOOS) == target {
		return v
	}
	build, err := buildinfo.ReadFile(path)
	if err != nil {
		return "unknown"
	}
	if v, ok := self.NormalizeVersion(build.Main.Version); ok {
		return v
	}
	return "dev"
}

func teamsStatusOwner(info lease.Info, now time.Time) string {
	who := fmt.Sprintf("%s (pid %d)", teamsOwnerHost(info), info.Head.PID)
	switch {
	case info.Live(now, lease.ProductionStale):
		return "Owner: " + who + " (live)"
	case info.HeadOK && info.Head.State == lease.Released:
		return "Owner: none (released by " + who + ")"
	default:
		return "Owner: none"
	}
}

func currentTeamsSnapshot(snap app.Snapshot, info lease.Info, domain string) bool {
	return snap.Generation == info.HeadGen && snap.Host == info.Head.Host && snap.PID == info.Head.PID && snap.Domain == domain
}

func teamsStatusPoll(snap app.Snapshot, info lease.Info, now time.Time) string {
	current := info.Live(now, lease.ProductionStale) && snap.Generation == info.HeadGen && snap.PID == info.Head.PID && snap.Host == info.Head.Host
	if snap.LastRead.IsZero() {
		return "Last poll: none recorded"
	}
	at := snap.LastRead
	line := fmt.Sprintf("Last poll: %s (%s ago)", at.Local().Format(time.RFC3339), max(0, now.Sub(at).Round(time.Second)))
	if !current {
		line += fmt.Sprintf(" by the helper on %s (pid %d), which is not running now", snap.Host, snap.PID)
	}
	return line
}

func writeInactiveTeamsCounts(cmd *cobra.Command, info lease.Info, snap app.Snapshot) (err error) {
	st, err := openTeamsStatusStore(info)
	if err != nil {
		return writeLine(cmd, "Store unreadable: %v", err)
	}
	if st == nil {
		return nil
	}
	defer func() { err = errors.Join(err, st.Close()) }()
	details, err := app.ReadTeamsDetails(st)
	if err != nil {
		return err
	}
	if details.Version != "" {
		if err := writeLine(cmd, "Running version: %s", details.Version); err != nil {
			return err
		}
	}
	return writeTeamsDetails(cmd, details, snap.Workflow.Enabled)
}

func writeTeamsDetails(cmd *cobra.Command, d app.TeamsDetails, workflow bool) error {
	update := "none pending"
	switch {
	case d.Installed != "":
		update = d.Installed + " (installed, pending restart)"
	case d.Scheduled != "":
		update = d.Scheduled + " (scheduled)"
	}
	return writeLine(cmd, "Helper update: %s\nSessions: %d (%d active, %d parked)\nRequests: %d queued, %d running\nUnsent messages: %d queued, %d sending, %d unconfirmed\nWorkflow cards: %s",
		update, d.Active+d.Parked, d.Active, d.Parked, d.Queued, d.Running, d.Unsent, d.Sending, d.Unconfirmed, workflowEnabledLabel(workflow))
}
