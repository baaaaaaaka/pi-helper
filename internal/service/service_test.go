package service_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/service"
)

type runnerFunc func(context.Context, string, ...string) ([]byte, error)

func (f runnerFunc) Run(ctx context.Context, tool string, args ...string) ([]byte, error) {
	return f(ctx, tool, args...)
}

func config(t *testing.T, goos string, runner service.Runner) service.Config {
	root := t.TempDir()
	return service.Config{GOOS: goos, Home: root, StateDir: filepath.Join(root, "s"), ConfigDir: filepath.Join(root, "config"), UID: "501", WindowsUser: "TEST\\alice", Runner: runner}
}

func manager(t *testing.T, cfg service.Config) *service.Manager {
	t.Helper()
	m, err := service.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func spec(cfg service.Config) service.Spec {
	return service.Spec{Executable: filepath.Join(cfg.Home, "bin with spaces", "pih"), WorkingDir: cfg.Home, Environment: map[string]string{"NO_PROXY": "*.test,<local>"}}
}

func TestSystemdUserInstallIsIdempotent(t *testing.T) {
	var calls []string
	cfg := config(t, "linux", runnerFunc(func(_ context.Context, tool string, args ...string) ([]byte, error) {
		calls = append(calls, tool+" "+strings.Join(args, " "))
		return nil, nil
	}))
	m := manager(t, cfg)
	for range 2 {
		if b, err := m.Install(t.Context(), spec(cfg), service.Prompt{}); b != service.Systemd || err != nil {
			t.Fatalf("install = %s, %v", b, err)
		}
	}
	path := filepath.Join(cfg.ConfigDir, "systemd", "user", "pih-teams.service")
	requireFileContents(t, path, " daemon run", "Restart=always", "RestartForceExitStatus=75", "Environment=NO_PROXY=*.test,<local>")
	for _, action := range []service.Action{service.Enable, service.Start, service.Restart, service.Status, service.Stop} {
		if _, err := m.Run(t.Context(), action); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"systemctl --user show-environment",
		"systemctl --user daemon-reload",
		"systemctl --user enable pih-teams.service",
		"systemctl --user start pih-teams.service",
		"systemctl --user restart pih-teams.service",
		"systemctl --user status --no-pager pih-teams.service",
		"systemctl --user stop pih-teams.service",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("commands %q, want %q", calls, want)
	}
	if err := m.Uninstall(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uninstalled unit still exists: %v", err)
	}
}

func TestSystemdAutoFallbackFailsClosedOnUnknownError(t *testing.T) {
	for _, sample := range []struct {
		msg  string
		want service.Backend
	}{
		{"Failed to connect to bus: No medium found", service.LocalSupervisor},
		{"unclassified systemctl failure", service.Auto},
	} {
		t.Run(sample.msg, func(t *testing.T) {
			cfg := config(t, "linux", runnerFunc(func(context.Context, string, ...string) ([]byte, error) {
				return []byte(sample.msg), errors.New("exit status 1")
			}))
			b, err := manager(t, cfg).Install(t.Context(), spec(cfg), service.Prompt{})
			if b != sample.want || (err == nil) != (sample.want == service.LocalSupervisor) {
				t.Fatalf("install = %s, %v", b, err)
			}
		})
	}
}

func TestLaunchAgentInstallAndControls(t *testing.T) {
	var calls []string
	loaded := false
	cfg := config(t, "darwin", runnerFunc(func(_ context.Context, tool string, args ...string) ([]byte, error) {
		calls = append(calls, tool+" "+strings.Join(args, " "))
		switch args[0] {
		case "print":
			if !loaded {
				return []byte("Could not find service"), errors.New("exit 113")
			}
			return []byte("state = running\n"), nil
		case "bootstrap":
			loaded = true
		case "bootout":
			loaded = false
		}
		return nil, nil
	}))
	m := manager(t, cfg)
	path := filepath.Join(cfg.Home, "Library", "LaunchAgents", "com.pih.teams.plist")
	for range 2 {
		if backend, err := m.Install(t.Context(), spec(cfg), service.Prompt{}); backend != service.LaunchAgent || err != nil {
			t.Fatalf("install = %s, %v", backend, err)
		}
	}
	requireFileContents(t, path, "<string>com.pih.teams</string>", "<string>daemon</string>", "<string>run</string>", "<key>KeepAlive</key>", "*.test,&lt;local&gt;")
	if len(calls) != 0 {
		t.Fatalf("install issued launchctl calls: %v", calls)
	}
	for _, action := range []service.Action{service.Enable, service.Start, service.Start, service.Restart, service.Stop} {
		if _, err := m.Run(t.Context(), action); err != nil {
			t.Fatal(err)
		}
	}
	target := "gui/501/com.pih.teams"
	want := []string{"launchctl enable " + target, "launchctl print " + target, "launchctl bootstrap gui/501 " + path,
		"launchctl print " + target, "launchctl bootout " + target, "launchctl bootstrap gui/501 " + path, "launchctl bootout " + target}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("commands %q, want %q", calls, want)
	}
}

func TestWindowsScheduledTaskInstallIsIdempotent(t *testing.T) {
	fake := &taskRunner{t: t}
	cfg := config(t, "windows", fake)
	m := manager(t, cfg)
	for range 2 {
		b, err := m.Install(t.Context(), spec(cfg), service.Prompt{})
		if b != service.WindowsTask || err != nil {
			t.Fatalf("install = %s, %v", b, err)
		}
	}
	if fake.created != 1 {
		t.Fatalf("task created %d times", fake.created)
	}
	requireFileContents(t, filepath.Join(cfg.StateDir, "pih-teams-task.xml"), "Pi Helper Teams bridge", "<RunLevel>LeastPrivilege</RunLevel>", "<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>", "<Command>powershell.exe</Command>")
}

func TestWSLTaskPermissionFallbackIsOneShotAndSticky(t *testing.T) {
	var notice bytes.Buffer
	fake := &taskRunner{t: t, deny: true, notice: &notice}
	cfg := config(t, "linux", fake)
	cfg.WSLDistro, cfg.WSLUser = "Debian", "alice"
	m := manager(t, cfg)
	for range 2 {
		b, err := m.Install(t.Context(), spec(cfg), service.Prompt{Policy: service.AskUAC, In: strings.NewReader("yes\n"), Out: &notice})
		if b != service.WSLStartup || err != nil {
			t.Fatalf("install = %s, %v", b, err)
		}
	}
	if fake.created != 1 || fake.elevated != 1 || fake.startup != 2 {
		t.Fatalf("create=%d elevated=%d startup=%d", fake.created, fake.elevated, fake.startup)
	}
	if _, err := m.Run(t.Context(), service.LoginStart); err != nil {
		t.Fatalf("disabled login start: %v", err)
	}
	if !strings.Contains(notice.String(), "NOTICE: USING WINDOWS STARTUP FALLBACK") {
		t.Fatalf("notice: %q", notice.String())
	}
	cfg.Backend = service.Systemd
	if _, err := manager(t, cfg).Backend(t.Context()); err == nil {
		t.Fatal("configured fallback allowed a second backend")
	}
}

func TestWSLRefusesFallbackWhenTaskCannotBeRetired(t *testing.T) {
	fake := &taskRunner{t: t, deny: true, installed: true, failStop: true}
	cfg := config(t, "linux", fake)
	cfg.WSLDistro, cfg.WSLUser = "Debian", "alice"
	b, err := manager(t, cfg).Install(t.Context(), spec(cfg), service.Prompt{Policy: service.SkipUAC})
	if err == nil || b != service.WSLTask || fake.startup != 0 {
		t.Fatalf("install = %s, %v, startup calls=%d", b, err, fake.startup)
	}
}

func TestWSLConfiguredStartupWhenTaskToolIsUnavailable(t *testing.T) {
	var notices bytes.Buffer
	fake := &taskRunner{t: t, unavailable: true}
	cfg := config(t, "linux", fake)
	cfg.WSLDistro, cfg.WSLUser = "Ubuntu", "alice"
	b, err := manager(t, cfg).Install(t.Context(), spec(cfg), service.Prompt{Out: &notices})
	if err != nil || b != service.WSLStartup || fake.startup != 1 {
		t.Fatalf("install = %s, %v, startup calls=%d", b, err, fake.startup)
	}
	if strings.Contains(notices.String(), "NEXT STEP") {
		t.Fatal("requested UAC for a task tool that is unavailable")
	}
}

type taskRunner struct {
	t                          *testing.T
	deny                       bool
	installed                  bool
	failStop                   bool
	unavailable                bool
	created, elevated, startup int
	notice                     *bytes.Buffer
}

func (r *taskRunner) Run(_ context.Context, tool string, args ...string) ([]byte, error) {
	r.t.Helper()
	switch tool {
	case "wslpath":
		if len(args) != 2 || args[0] != "-w" {
			r.t.Fatalf("unexpected wslpath command: %q", args)
		}
		return []byte(args[1]), nil
	case "powershell.exe":
		script := args[len(args)-1]
		switch {
		case strings.Contains(script, "-Verb RunAs"):
			r.elevated++
			if r.notice == nil || !strings.Contains(r.notice.String(), "NEXT STEP: TYPE yes TO CONTINUE") {
				r.t.Fatal("UAC opened before notice")
			}
			return []byte("UAC cancelled"), errors.New("exit 1")
		case strings.Contains(script, "Set-Content"):
			r.startup++
			for _, s := range []string{"CreateObject", "PIH_TEAMS_STARTUP_KICK=1", "teams service start", "0, False"} {
				if !strings.Contains(script, s) {
					r.t.Fatalf("missing %q in Startup script", s)
				}
			}
			if r.installed {
				r.t.Fatal("Startup configured with active scheduled task")
			}
			return nil, nil
		default:
			return nil, fmt.Errorf("unhandled PowerShell call: %s", script)
		}
	case "schtasks.exe":
		if r.unavailable {
			return nil, exec.ErrNotFound
		}
		return r.schtasks(args)
	default:
		return nil, fmt.Errorf("unhandled tool %s", tool)
	}
}

func (r *taskRunner) schtasks(args []string) ([]byte, error) {
	switch args[0] {
	case "/Query":
		if r.installed {
			return []byte("<Task><Settings><Enabled>true</Enabled></Settings></Task>"), nil
		}
		return []byte("ERROR: The system cannot find the file specified."), errors.New("exit 1")
	case "/Create":
		r.created++
		if !strings.HasSuffix(args[4], ".xml") {
			r.t.Fatalf("expected XML path, got %q", args)
		}
		task, err := os.ReadFile(args[4])
		if err != nil || !bytes.HasPrefix(task, []byte{0xff, 0xfe}) {
			r.t.Fatalf("expected Scheduler XML in UTF-16: %v", err)
		}
		if r.deny {
			return []byte("Access is denied."), errors.New("exit 1")
		}
		r.installed = true
		return nil, nil
	case "/Change":
		return nil, nil
	case "/End":
		if r.failStop {
			return nil, errors.New("cannot stop task")
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("unhandled schtasks command: %q", args)
	}
}

func requireFileContents(t *testing.T, path string, want ...string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range want {
		if !strings.Contains(string(body), expected) {
			t.Fatalf("%s lacks %q\n%s", path, expected, body)
		}
	}
}

func TestStartLoadedIdleLaunchAgent(t *testing.T) {
	var calls []string
	cfg := config(t, "darwin", runnerFunc(func(_ context.Context, tool string, args ...string) ([]byte, error) {
		calls = append(calls, tool+" "+strings.Join(args, " "))
		return []byte("gui/501/com.pih.teams = {\n\tstate = not running\n}\n"), nil
	}))
	m := manager(t, cfg)
	if _, err := m.Install(t.Context(), spec(cfg), service.Prompt{}); err != nil {
		t.Fatal(err)
	}
	if installed, running, err := m.Installation(t.Context()); !installed || running || err != nil {
		t.Errorf("installation = %v, %v, %v", installed, running, err)
	}
	if _, err := m.Run(t.Context(), service.Start); err != nil {
		t.Fatal(err)
	}
	want := "launchctl kickstart gui/501/com.pih.teams"
	if calls[len(calls)-1] != want {
		t.Fatalf("calls %q, want %q last", calls, want)
	}
}

func TestStartEnablesDisabledScheduledTask(t *testing.T) {
	enabled := false
	cfg := config(t, "windows", runnerFunc(func(_ context.Context, tool string, args ...string) ([]byte, error) {
		if args[0] == "/Change" && args[len(args)-1] == "/ENABLE" {
			enabled = true
		}
		if args[0] == "/Run" && !enabled {
			return nil, errors.New("task is disabled")
		}
		return nil, nil
	}))
	if _, err := manager(t, cfg).Run(t.Context(), service.Start); err != nil || !enabled {
		t.Fatalf("start: enabled=%v, %v", enabled, err)
	}
}
