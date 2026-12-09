package service

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

func (m *Manager) launchPath() string {
	return filepath.Join(m.cfg.Home, "Library", "LaunchAgents", launchLabel+".plist")
}

func (m *Manager) runLaunchctl(ctx context.Context, action Action) ([]byte, error) {
	domain := "gui/" + m.cfg.UID
	target := domain + "/" + launchLabel
	switch action {
	case Enable, Disable:
		return m.command(ctx, "launchctl", string(action), target)
	case Status:
		return m.command(ctx, "launchctl", "print", target)
	case Stop:
		data, err := m.command(ctx, "launchctl", "bootout", target)
		if launchAgentMissing(err) {
			return data, nil
		}
		return data, err
	case Start:
		data, err := m.command(ctx, "launchctl", "print", target)
		if launchAgentMissing(err) {
			return m.command(ctx, "launchctl", "bootstrap", domain, m.launchPath())
		}
		if err != nil || launchAgentRunning(data) {
			return nil, err
		}
		return m.command(ctx, "launchctl", "kickstart", target)
	case Restart:
		if data, err := m.runLaunchctl(ctx, Stop); err != nil {
			return data, err
		}
		return m.command(ctx, "launchctl", "bootstrap", domain, m.launchPath())
	default:
		return nil, fmt.Errorf("unsupported Teams service action for LaunchAgent: %s", action)
	}
}

func launchAgentRunning(report []byte) bool {
	for line := range strings.SplitSeq(string(report), "\n") {
		if state, ok := strings.CutPrefix(strings.TrimSpace(line), "state = "); ok {
			return state == "running"
		}
	}
	return false
}

func launchAgentMissing(err error) bool {
	if err == nil {
		return false
	}
	detail := strings.ToLower(err.Error())
	return strings.Contains(detail, "could not find service") || strings.Contains(detail, "no such process")
}

func (m *Manager) uninstallLaunchAgent(ctx context.Context) error {
	installed, err := regularFile(m.launchPath())
	if err != nil || !installed {
		return err
	}
	if _, err := m.runLaunchctl(ctx, Stop); err != nil {
		return err
	}
	return removeConfig(m.launchPath())
}

func buildLaunchAgent(spec Spec) string {
	args := append([]string{spec.Executable}, daemonArgs()...)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	b.WriteString("<dict>\n")
	b.WriteString("\t<key>Label</key>\n\t<string>" + xmlEscape(launchLabel) + "</string>\n")
	b.WriteString("\t<key>Disabled</key>\n\t<true/>\n")
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, arg := range args {
		b.WriteString("\t\t<string>" + xmlEscape(arg) + "</string>\n")
	}
	b.WriteString("\t</array>\n")
	b.WriteString("\t<key>WorkingDirectory</key>\n\t<string>" + xmlEscape(spec.WorkingDir) + "</string>\n")
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n\t<dict>\n")
	b.WriteString("\t\t<key>SuccessfulExit</key>\n\t\t<false/>\n")
	b.WriteString("\t</dict>\n")
	b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
	for _, entry := range environmentEntries(spec.Environment) {
		key, value, _ := strings.Cut(entry, "=")
		b.WriteString("\t\t<key>" + xmlEscape(key) + "</key>\n\t\t<string>" + xmlEscape(value) + "</string>\n")
	}
	b.WriteString("\t</dict>\n")
	b.WriteString("</dict>\n")
	b.WriteString("</plist>\n")
	return b.String()
}

func xmlEscape(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return replacer.Replace(s)
}
