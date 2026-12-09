package service

import (
	"context"
	"strings"
)

// Installation reports whether the configured service exists and is running.
func (m *Manager) Installation(ctx context.Context) (installed, running bool, err error) {
	switch m.cfg.GOOS {
	case "darwin":
		installed, err = regularFile(m.launchPath())
		if err != nil || !installed {
			return installed, false, err
		}
		report, err := m.runLaunchctl(ctx, Status)
		if launchAgentMissing(err) {
			err = nil
			return true, false, nil
		}
		return true, err == nil && launchAgentRunning(report), err
	case "windows":
		return m.taskInstallation(ctx)
	}
	backend, err := m.configuredLinuxBackend(ctx)
	if err != nil {
		return false, false, err
	}
	switch backend {
	case Systemd:
		out, err := m.systemctl(ctx, "show", "--property=ActiveState", "--value", systemdUnit)
		return true, strings.TrimSpace(string(out)) == "active", err
	case LocalSupervisor, WSLStartup:
		running, err := m.localStatus()
		return true, running, err
	case WSLTask:
		return m.taskInstallation(ctx)
	default:
		return false, false, nil
	}
}

func (m *Manager) taskInstallation(ctx context.Context) (installed, running bool, err error) {
	task, err := m.queryTask(ctx)
	if task == nil || err != nil {
		return false, false, err
	}
	out, err := m.powerShell(ctx, "(Get-ScheduledTask -TaskName "+powershellSingleQuote(m.taskName())+").State.ToString()")
	switch state := strings.TrimSpace(string(out)); state {
	case "Running", "Queued":
		return true, true, err
	default:
		return true, false, err
	}
}
