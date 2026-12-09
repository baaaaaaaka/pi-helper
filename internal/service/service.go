// Package service manages the host's single pih daemon restart authority.
package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
)

type Backend string

const (
	Auto            Backend = ""
	Systemd         Backend = "systemd-user"
	LocalSupervisor Backend = "local-supervisor"
	LaunchAgent     Backend = "launchagent"
	WindowsTask     Backend = "windows-task-scheduler"
	WSLTask         Backend = "wsl-windows-task-scheduler"
	WSLStartup      Backend = "wsl-startup-local-supervisor"

	systemdUnit     = "pih-teams.service"
	launchLabel     = "com.pih.teams"
	windowsTaskName = "Pi Helper Teams Bridge"
)

type Action string

const (
	Enable     Action = "enable"
	Disable    Action = "disable"
	Start      Action = "start"
	Stop       Action = "stop"
	Restart    Action = "restart"
	Status     Action = "status"
	LoginStart Action = "login-start"
)

type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

type Spec struct {
	Executable  string
	WorkingDir  string
	Environment map[string]string
}

type Config struct {
	GOOS           string
	Home           string
	ConfigDir      string
	StateDir       string
	UID            string
	WSLDistro      string
	WSLUser        string
	WindowsUser    string
	Backend        Backend
	Runner         Runner
	ResolveRuntime func(context.Context, Spec) (string, error)
	WatchRuntime   func(context.Context, Spec) (string, error)
}

type Manager struct {
	cfg   Config
	child func(context.Context, Spec, io.Writer) error
}

func New(cfg Config) (*Manager, error) {
	for _, path := range [...]string{cfg.Home, cfg.ConfigDir, cfg.StateDir} {
		if len(path) > maxPathBytes || !cleanString(path) || !hostAbsolute(cfg.GOOS, path) {
			return nil, errors.New("pih service requires absolute home, config and host-local state directories")
		}
	}
	if cfg.GOOS == "darwin" && !validUID(cfg.UID) {
		return nil, errors.New("pih LaunchAgent requires a numeric uid")
	}
	if cfg.GOOS == "linux" && cfg.WSLDistro != "" && !validWSLIdentity(cfg) {
		return nil, errors.New("pih WSL service requires a Linux user")
	}
	if !backendAllowed(cfg) {
		return nil, fmt.Errorf("unsupported pih backend %q for %s", cfg.Backend, cfg.GOOS)
	}
	if cfg.Runner == nil {
		cfg.Runner = execRunner{wsl: cfg.WSLDistro != ""}
	}
	return &Manager{cfg: cfg, child: runDaemon}, nil
}

func backendAllowed(cfg Config) bool {
	switch cfg.GOOS {
	case "darwin":
		return cfg.Backend == Auto || cfg.Backend == LaunchAgent
	case "windows":
		return cfg.Backend == Auto || cfg.Backend == WindowsTask
	case "linux":
		return cfg.Backend == Auto || cfg.Backend == Systemd || cfg.Backend == LocalSupervisor ||
			(cfg.WSLDistro != "" && cfg.Backend == WSLTask)
	default:
		return false
	}
}

func validWSLIdentity(cfg Config) bool {
	return cfg.WSLUser != "" && len(cfg.WSLUser) <= maxPathBytes && len(cfg.WSLDistro) <= maxPathBytes &&
		cleanString(cfg.WSLUser) && cleanString(cfg.WSLDistro)
}

func validUID(uid string) bool {
	return len(uid) > 0 && len(uid) <= 10 && strings.IndexFunc(uid, func(r rune) bool { return r < '0' || r > '9' }) == -1
}

func hostAbsolute(goos, path string) bool {
	if goos == "windows" && len(path) >= 3 && path[1] == ':' {
		return path[2] == '\\' || path[2] == '/'
	}
	return filepath.IsAbs(path)
}

func (m *Manager) Backend(ctx context.Context) (Backend, error) {
	switch m.cfg.GOOS {
	case "darwin":
		return LaunchAgent, nil
	case "windows":
		return WindowsTask, nil
	default:
		return m.linuxBackend(ctx)
	}
}

func (m *Manager) linuxBackend(ctx context.Context) (Backend, error) {
	configured, err := m.configuredLinuxBackend(ctx)
	if err != nil {
		return Auto, err
	}
	if configured != Auto {
		requested := m.cfg.Backend
		if requested != Auto && requested != configured && !(requested == WSLTask && configured == WSLStartup) {
			return Auto, fmt.Errorf("pih service already uses %s; select that backend to uninstall it before changing backend", configured)
		}
		return configured, nil
	}
	if m.cfg.Backend != Auto {
		return m.cfg.Backend, nil
	}
	if m.cfg.WSLDistro != "" {
		return WSLTask, nil
	}
	return m.probeSystemd(ctx)
}

func (m *Manager) configuredLinuxBackend(ctx context.Context) (Backend, error) {
	local, localErr := m.readLocal(ctx)
	unit, err := regularFile(m.systemdPath())
	if err != nil {
		return Auto, err
	}
	if localErr != nil && !errors.Is(localErr, os.ErrNotExist) {
		return Auto, localErr
	}
	task := false
	if m.cfg.WSLDistro != "" {
		task, err = m.taskConfigured()
		if err != nil {
			return Auto, err
		}
	}
	switch {
	case (localErr == nil && (unit || task)) || (unit && task):
		return Auto, errors.New("multiple pih service backends are configured")
	case localErr == nil:
		return local.backend, nil
	case unit:
		return Systemd, nil
	case task:
		return WSLTask, nil
	default:
		return Auto, nil
	}
}

func (m *Manager) Install(ctx context.Context, spec Spec, prompt Prompt) (Backend, error) {
	return m.installService(ctx, spec, prompt, "")
}

func (m *Manager) Bootstrap(ctx context.Context, spec Spec, prompt Prompt) (Backend, error) {
	return m.installService(ctx, spec, prompt, Enable)
}

func (m *Manager) installService(ctx context.Context, spec Spec, prompt Prompt, followup Action) (backend Backend, err error) {
	if err := validateSpec(m.cfg.GOOS, spec); err != nil {
		return Auto, err
	}
	err = m.withLock(func() error {
		backend, err = m.install(ctx, spec, prompt)
		if err != nil || followup == "" {
			return err
		}
		_, err = m.run(ctx, followup)
		return err
	})
	return backend, err
}

func (m *Manager) install(ctx context.Context, spec Spec, prompt Prompt) (Backend, error) {
	backend, err := m.Backend(ctx)
	if err != nil {
		return backend, err
	}
	switch backend {
	case Systemd:
		err = m.installSystemd(ctx, spec)
	case LaunchAgent:
		err = writeConfig(m.launchPath(), buildLaunchAgent(spec))
	case WindowsTask, WSLTask:
		return m.installWindows(ctx, backend, spec, prompt)
	case WSLStartup:
		err = m.installStartup(ctx, spec)
	default:
		err = m.installLocal(ctx, spec, backend)
	}
	return backend, err
}

func (m *Manager) Run(ctx context.Context, action Action) (out []byte, err error) {
	if action == Status {
		return m.run(ctx, action)
	}
	err = m.withLock(func() error {
		out, err = m.run(ctx, action)
		return err
	})
	return out, err
}

func (m *Manager) run(ctx context.Context, action Action) ([]byte, error) {
	backend, err := m.Backend(ctx)
	if err != nil {
		return nil, err
	}
	if action == LoginStart && backend != WSLStartup {
		return nil, nil
	}
	switch backend {
	case Systemd:
		return m.runSystemd(ctx, action)
	case LaunchAgent:
		return m.runLaunchctl(ctx, action)
	case WindowsTask, WSLTask:
		return m.runTask(ctx, action)
	default:
		return m.runLocal(ctx, action)
	}
}

func (m *Manager) Uninstall(ctx context.Context) error {
	return m.withLock(func() error {
		backend, err := m.Backend(ctx)
		if err != nil {
			return err
		}
		switch backend {
		case Systemd:
			return m.uninstallSystemd(ctx)
		case LaunchAgent:
			return m.uninstallLaunchAgent(ctx)
		case WindowsTask, WSLTask:
			return m.uninstallTask(ctx)
		case WSLStartup:
			if err := m.removeStartup(ctx); err != nil {
				return err
			}
			return m.uninstallLocal(ctx)
		default:
			return m.uninstallLocal(ctx)
		}
	})
}

func (m *Manager) withLock(fn func() error) (err error) {
	if err := os.MkdirAll(m.cfg.StateDir, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(m.cfg.StateDir, "service.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errors.New("pih service operation in progress")
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	return fn()
}
