package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const systemdProbeTimeout = 2 * time.Second

func daemonArgs() []string { return []string{"daemon", "run"} }

func (m *Manager) systemdPath() string {
	return filepath.Join(m.cfg.ConfigDir, "systemd", "user", systemdUnit)
}

func (m *Manager) systemctl(ctx context.Context, args ...string) ([]byte, error) {
	return m.command(ctx, "systemctl", append([]string{"--user"}, args...)...)
}

func (m *Manager) probeSystemd(ctx context.Context) (Backend, error) {
	ctx, cancel := context.WithTimeout(ctx, systemdProbeTimeout)
	defer cancel()
	_, err := m.systemctl(ctx, "show-environment")
	switch {
	case err == nil:
		return Systemd, nil
	case systemdUnavailable(err):
		return LocalSupervisor, nil
	default:
		return Auto, fmt.Errorf("verify systemd --user availability for Linux Teams service auto backend: %w", err)
	}
}

func systemdUnavailable(err error) bool {
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, detail := range [...]string{
		"failed to connect to bus: no medium found",
		"failed to connect to bus: no such file or directory",
		"failed to connect to bus: connection refused",
		"failed to connect to user scope bus",
		"system has not been booted with systemd",
		"$xdg_runtime_dir and $dbus_session_bus_address not defined",
	} {
		if strings.Contains(message, detail) {
			return true
		}
	}
	return false
}

func (m *Manager) installSystemd(ctx context.Context, spec Spec) error {
	path := m.systemdPath()
	content := buildSystemdUnit(spec)
	old, err := readConfig(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if bytes.Equal(old, []byte(content)) {
		return nil
	}
	if err := writeConfig(path, content); err != nil {
		return err
	}
	if _, err := m.systemctl(ctx, "daemon-reload"); err != nil {
		if old == nil {
			return errors.Join(err, removeConfig(path))
		}
		return errors.Join(err, writeConfig(path, string(old)))
	}
	return nil
}

func (m *Manager) runSystemd(ctx context.Context, action Action) ([]byte, error) {
	switch action {
	case Enable, Disable, Start, Stop, Restart:
		return m.systemctl(ctx, string(action), systemdUnit)
	case Status:
		return m.systemctl(ctx, "status", "--no-pager", systemdUnit)
	default:
		return nil, fmt.Errorf("unsupported Teams service action for systemd: %s", action)
	}
}

func (m *Manager) uninstallSystemd(ctx context.Context) error {
	installed, err := regularFile(m.systemdPath())
	if err != nil || !installed {
		return err
	}
	if _, err := m.systemctl(ctx, "disable", "--now", systemdUnit); err != nil {
		return err
	}
	if err := removeConfig(m.systemdPath()); err != nil {
		return err
	}
	_, err = m.systemctl(ctx, "daemon-reload")
	return err
}

func escapeSystemdExec(value string) string {
	return strings.NewReplacer("%", "%%", "$", "$$").Replace(value)
}

func buildSystemdUnit(spec Spec) string {
	args := []string{systemdQuoteArg(escapeSystemdExec(spec.Executable))}
	for _, arg := range daemonArgs() {
		args = append(args, systemdQuoteArg(arg))
	}
	execStart := strings.Join(args, " ")

	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=Pi Helper Teams bridge\n")
	b.WriteString("\n")
	b.WriteString("[Service]\n")
	b.WriteString("Type=simple\n")
	b.WriteString("WorkingDirectory=")
	b.WriteString(systemdQuoteArg(strings.ReplaceAll(spec.WorkingDir, "%", "%%")))
	b.WriteString("\n")
	b.WriteString("ExecStart=")
	b.WriteString(execStart)
	b.WriteString("\n")
	// The helper exits 75 for `helper restart` and updates (a new instance
	// on the same state) and always runs while the service is enabled.
	b.WriteString("Restart=always\n")
	b.WriteString("RestartForceExitStatus=75\n")
	b.WriteString("RestartSec=10s\n")
	for _, entry := range environmentEntries(spec.Environment) {
		b.WriteString("Environment=")
		b.WriteString(systemdQuoteArg(strings.ReplaceAll(entry, "%", "%%")))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString("[Install]\n")
	b.WriteString("WantedBy=default.target\n")
	return b.String()
}

func systemdQuoteArg(s string) string {
	if s == "" {
		return `""`
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return r <= ' ' || r == '"' || r == '\\' || r == '\'' || r == ';'
	}) == -1 {
		return s
	}
	return strconv.Quote(s)
}
