package service

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxTaskCommandLine = 30000

type taskSettings struct {
	Enabled *bool
}

func (m *Manager) taskPath() string {
	return filepath.Join(m.cfg.StateDir, "pih-teams-task.xml")
}

func (m *Manager) taskPendingPath() string {
	return m.taskPath() + ".pending"
}

func (m *Manager) taskConfigured() (bool, error) {
	exists, err := regularFile(m.taskPath())
	if exists || err != nil {
		return exists, err
	}
	return regularFile(m.taskPendingPath())
}

func (m *Manager) task(ctx context.Context, action string, more ...string) ([]byte, error) {
	args := []string{action, "/TN", m.taskName()}
	return m.command(ctx, "schtasks.exe", append(args, more...)...)
}

func (m *Manager) powerShell(ctx context.Context, script string) ([]byte, error) {
	args := []string{"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", "$ErrorActionPreference='Stop'; " + script}
	return m.command(ctx, "powershell.exe", args...)
}

func (m *Manager) windowsUser(ctx context.Context) (string, error) {
	user := m.cfg.WindowsUser
	if user == "" {
		output, err := m.powerShell(ctx, "[System.Security.Principal.WindowsIdentity]::GetCurrent().Name")
		if err != nil {
			return "", err
		}
		user = strings.TrimSpace(string(output))
	}
	if user == "" || len(user) > maxPathBytes || !cleanString(user) {
		return "", errors.New("current Windows user is invalid")
	}
	return user, nil
}

func (m *Manager) installWindows(ctx context.Context, backend Backend, spec Spec, prompt Prompt) (Backend, error) {
	user, err := m.windowsUser(ctx)
	if err != nil {
		return backend, err
	}
	command := m.taskCommand(spec)
	if len(windowsCommandLine(command.args)) > maxTaskCommandLine {
		return backend, errors.New("pih Scheduled Task command line is too long")
	}
	body := buildWindowsTaskXML(command, user)
	err = m.registerTask(ctx, body, directTask)
	if err == nil {
		return backend, nil
	}
	cleanupAccess := directTask
	if isTeamsServiceWindowsAccessDeniedError(err) {
		approved, promptErr := confirmUAC(prompt)
		if promptErr != nil {
			return backend, errors.Join(err, promptErr)
		}
		if approved {
			cleanupAccess = elevatedTask
			err = m.registerTask(ctx, body, elevatedTask)
			if err == nil {
				return backend, nil
			}
		}
	} else if !isTeamsServiceWindowsScheduledTasksUnavailableError(err) {
		return backend, err
	}
	if backend != WSLTask {
		return backend, err
	}
	if retireErr := m.retireForFallback(ctx, cleanupAccess); retireErr != nil {
		return backend, fmt.Errorf("Windows Startup fallback is unsafe because the Scheduled Task could not be retired: %w",
			errors.Join(err, retireErr))
	}
	if printErr := printStartupFallback(prompt.Out, err); printErr != nil {
		return backend, printErr
	}
	return WSLStartup, m.installStartup(ctx, spec)
}

func (m *Manager) retireForFallback(ctx context.Context, access taskAccess) error {
	err := m.uninstallTask(ctx)
	if err == nil {
		return nil
	}
	if isTeamsServiceWindowsScheduledTasksUnavailableError(err) {
		configured, checkErr := m.taskConfigured()
		if checkErr != nil {
			return errors.Join(err, checkErr)
		}
		if !configured {
			return nil
		}
	}
	if access != elevatedTask {
		return err
	}
	if cleanupErr := m.retireElevated(ctx); cleanupErr != nil {
		return errors.Join(err, cleanupErr)
	}
	return m.removeTaskFiles()
}

func (m *Manager) retireElevated(ctx context.Context) error {
	script := "$ErrorActionPreference='Stop'; $name=" + powershellSingleQuote(m.taskName()) +
		"; try { $task=Get-ScheduledTask -TaskPath '\\' -TaskName $name } catch {" +
		" if ($_.CategoryInfo.Category -eq 'ObjectNotFound') { exit 0 }; throw }; " +
		"Disable-ScheduledTask -InputObject $task | Out-Null; Stop-ScheduledTask -InputObject $task;" +
		"if ((Get-ScheduledTask -TaskPath '\\' -TaskName $name).State -in 'Running','Queued') { throw 'pih Scheduled Task is still running' };" +
		"Unregister-ScheduledTask -TaskPath '\\' -TaskName $name -Confirm:$false"
	return m.runElevated(ctx, "WindowsPowerShell\\v1.0\\powershell.exe", encodedPowerShell(script))
}

type taskAccess uint8

const (
	directTask taskAccess = iota
	elevatedTask
)

func (m *Manager) registerTask(ctx context.Context, body string, access taskAccess) error {
	prior, err := readConfig(m.taskPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	settings, err := m.queryTask(ctx)
	if err != nil && (access != elevatedTask || !isTeamsServiceWindowsAccessDeniedError(err)) {
		return err
	}
	if settings != nil && bytes.Equal(prior, []byte(body)) {
		return removeConfig(m.taskPendingPath())
	}
	if settings != nil && settings.Enabled != nil && *settings.Enabled {
		body = strings.Replace(body, "<Hidden>true</Hidden><Enabled>false</Enabled>", "<Hidden>true</Hidden><Enabled>true</Enabled>", 1)
	}
	if err := writeConfig(m.taskPendingPath(), body); err != nil {
		return err
	}
	if err := m.createTask(ctx, body, access); err != nil {
		return err
	}
	// Persist the disabled template so repeated installs do not change the state.
	template := strings.Replace(body, "<Hidden>true</Hidden><Enabled>true</Enabled>", "<Hidden>true</Hidden><Enabled>false</Enabled>", 1)
	if err := writeConfig(m.taskPath(), template); err != nil {
		return err
	}
	return removeConfig(m.taskPendingPath())
}

func (m *Manager) queryTask(ctx context.Context) (*taskSettings, error) {
	output, err := m.task(ctx, "/Query", "/XML")
	if taskMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var task struct {
		XMLName  xml.Name
		Settings taskSettings
	}
	decoder := xml.NewDecoder(bytes.NewReader(decodeTaskXML(output)))
	decoder.CharsetReader = taskXMLCharset
	if err := decoder.Decode(&task); err != nil {
		return nil, fmt.Errorf("parse pih Scheduled Task XML: %w", err)
	}
	if task.XMLName.Local != "Task" || task.Settings.Enabled == nil {
		return nil, errors.New("pih Scheduled Task XML has no enabled state")
	}
	return &task.Settings, nil
}

func (m *Manager) createTask(ctx context.Context, body string, access taskAccess) (err error) {
	f, err := os.CreateTemp(m.cfg.StateDir, ".pih-task-*.xml")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, removeConfig(f.Name())) }()
	_, err = f.Write(encodeTaskXML(body))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	path := f.Name()
	if m.cfg.WSLDistro != "" {
		data, err := m.command(ctx, "wslpath", "-w", path)
		if err != nil {
			return err
		}
		path = strings.TrimSpace(string(data))
		if path == "" {
			return errors.New("wslpath returned an empty Windows task XML path")
		}
	}
	args := []string{"/Create", "/TN", m.taskName(), "/XML", path, "/F"}
	if access == elevatedTask {
		return m.createTaskElevated(ctx, args)
	}
	_, err = m.command(ctx, "schtasks.exe", args...)
	return err
}

func (m *Manager) createTaskElevated(ctx context.Context, args []string) error {
	return m.runElevated(ctx, "schtasks.exe", args)
}

func (m *Manager) runElevated(ctx context.Context, executable string, args []string) error {
	script := "$p=Start-Process -FilePath (Join-Path $env:SystemRoot " + powershellSingleQuote("System32\\"+executable) + ")" +
		" -Verb RunAs -Wait -PassThru -ArgumentList " + powershellSingleQuote(windowsCommandLine(args)) + "; exit $p.ExitCode"
	_, err := m.powerShell(ctx, script)
	return err
}

func (m *Manager) runTask(ctx context.Context, action Action) ([]byte, error) {
	switch action {
	case Enable:
		return m.task(ctx, "/Change", "/ENABLE")
	case Disable:
		return m.task(ctx, "/Change", "/DISABLE")
	case Start:
		return m.startTask(ctx)
	case Stop:
		return nil, m.stopTask(ctx)
	case Restart:
		if err := m.stopTask(ctx); err != nil {
			return nil, err
		}
		return m.startTask(ctx)
	case Status:
		return m.task(ctx, "/Query", "/V", "/FO", "LIST")
	default:
		return nil, fmt.Errorf("unsupported Teams service action for Task Scheduler: %s", action)
	}
}

func (m *Manager) startTask(ctx context.Context) ([]byte, error) {
	if out, err := m.runTask(ctx, Enable); err != nil {
		return out, err
	}
	return m.task(ctx, "/Run")
}

func (m *Manager) uninstallTask(ctx context.Context) error {
	settings, err := m.queryTask(ctx)
	if err != nil {
		return err
	}
	if settings == nil {
		return m.removeTaskFiles()
	}
	if _, err := m.task(ctx, "/Change", "/DISABLE"); err != nil {
		return err
	}
	if err := m.stopTask(ctx); err != nil {
		return err
	}
	if _, err := m.task(ctx, "/Delete", "/F"); err != nil {
		return err
	}
	return m.removeTaskFiles()
}

func (m *Manager) removeTaskFiles() error {
	return errors.Join(removeConfig(m.taskPath()), removeConfig(m.taskPendingPath()))
}

func (m *Manager) stopTask(ctx context.Context) error {
	if _, err := m.task(ctx, "/End"); err != nil {
		return err
	}
	script := "$task = Get-ScheduledTask -TaskName " + powershellSingleQuote(m.taskName()) +
		"; if ($task.State -in 'Running','Queued') { throw 'pih Scheduled Task is still running' }"
	_, err := m.powerShell(ctx, script)
	return err
}

func taskMissing(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "the system cannot find the file specified") || strings.Contains(message, "0x80070002")
}
