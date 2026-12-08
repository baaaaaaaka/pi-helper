package service

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTeamsServiceWindowsAccessDeniedErrorMatrix(t *testing.T) {
	accessDenied := []string{
		"Register-ScheduledTask : Access is denied.",
		"powershell.exe -Command Register-ScheduledTask failed: exit status 1\nRegister-ScheduledTask : Access is denied.\nAt line:1 char:1\n+ Register-ScheduledTask ...",
		"Register-ScheduledTask : Permission denied.",
		"UnauthorizedAccessException: Access to the path is denied.",
		"FullyQualifiedErrorId : AccessDenied",
		"Exception from HRESULT: 0x80070005 (E_ACCESSDENIED)",
		"Register-ScheduledTask : 拒绝访问。",
		"Register-ScheduledTask : 存取被拒。",
		"Register-ScheduledTask : Zugriff verweigert.",
		"Register-ScheduledTask : Acceso denegado.",
		"Register-ScheduledTask : Accès refusé.",
		"Register-ScheduledTask : Accesso negato.",
	}
	for _, sample := range accessDenied {
		if !isTeamsServiceWindowsAccessDeniedError(errors.New(sample)) {
			t.Fatalf("access denied sample was not classified:\n%s", sample)
		}
	}

	unknown := []string{
		"Register-ScheduledTask failed: exit status 1",
		"powershell.exe -Command \"if (-not $actionMatches) { throw 'Teams WSL Scheduled Task action did not refresh; access is denied or task is protected' }\" failed: exit status 1",
		"Register-ScheduledTask : The task XML contains a value which is incorrectly formatted.",
		"Get-ScheduledTask : The system cannot find the file specified.",
	}
	for _, sample := range unknown {
		if isTeamsServiceWindowsAccessDeniedError(errors.New(sample)) {
			t.Fatalf("unknown Windows Scheduled Task error was incorrectly classified as access denied:\n%s", sample)
		}
	}
}

func TestTeamsServiceWindowsScheduledTasksUnavailableErrorMatrix(t *testing.T) {
	unavailable := []string{
		"Register-ScheduledTask : The term 'Register-ScheduledTask' is not recognized as the name of a cmdlet",
		"powershell.exe -Command Register-ScheduledTask failed: exit status 1\nRegister-ScheduledTask : The term 'Register-ScheduledTask' is not recognized as the name of a cmdlet.\nAt line:1 char:1\n+ Register-ScheduledTask ...\nCommandNotFoundException",
		"Get-ScheduledTask : The term 'Get-ScheduledTask' is not recognized as the name of a cmdlet",
		"The module 'ScheduledTasks' could not be loaded. For more information, run 'Import-Module ScheduledTasks'.",
		"Import-Module : The specified module 'ScheduledTasks' was not loaded because no valid module file was found",
	}
	for _, sample := range unavailable {
		if !isTeamsServiceWindowsScheduledTasksUnavailableError(errors.New(sample)) {
			t.Fatalf("ScheduledTasks unavailable sample was not classified:\n%s", sample)
		}
	}

	unknown := []string{
		"Register-ScheduledTask failed: exit status 1",
		"Register-ScheduledTask : The task XML contains a value which is incorrectly formatted.",
		"Register-ScheduledTask : Access is denied.",
	}
	for _, sample := range unknown {
		if isTeamsServiceWindowsScheduledTasksUnavailableError(errors.New(sample)) {
			t.Fatalf("unknown Windows Scheduled Task error was incorrectly classified as cmdlet unavailable:\n%s", sample)
		}
	}
}

func TestTeamsServiceWSLArgumentsUseExecToBypassLoginShell(t *testing.T) {
	m := Manager{cfg: Config{WSLDistro: "Debian", WSLUser: "baka"}}
	spec := Spec{
		Executable: "/home/baka/.local/bin/pih",
		WorkingDir: "/home/baka",
		Environment: map[string]string{
			"PIH_TEAMS_SERVICE": "1",
			"NO_PROXY":          "*.corp.example,corp.example,<local>",
		},
	}
	args := m.taskCommand(spec).args
	joined := strings.Join(args, "\x00")
	if strings.Contains(joined, "\x00--\x00env\x00") {
		t.Fatalf("WSL service args should not route env through the login shell: %#v", args)
	}
	if !strings.Contains(joined, "\x00--exec\x00env\x00") {
		t.Fatalf("WSL service args should use --exec env to preserve glob proxy values: %#v", args)
	}
	if !slices.Contains(args, "NO_PROXY=*.corp.example,corp.example,<local>") {
		t.Fatalf("WSL service args should preserve raw NO_PROXY value for env: %#v", args)
	}
}

func TestWSLStartupEntryIsOneShotServiceStartGolden(t *testing.T) {
	root := filepath.Join("/home/alice", "state")
	m := Manager{cfg: Config{WSLDistro: "Ubuntu", WSLUser: "alice", StateDir: root}}
	spec := Spec{
		Executable:  "/home/alice/bin/pih",
		WorkingDir:  "/home/alice/work dir",
		Environment: map[string]string{"NO_COLOR": "1"},
	}
	got := m.startupVBS(spec)
	want := "CreateObject(\"WScript.Shell\").Run \"wsl.exe -d Ubuntu -u alice --cd \"\"/home/alice/work dir\"\" --exec env " +
		"NO_COLOR=1 PIH_TEAMS_STARTUP_KICK=1 /home/alice/bin/pih teams service start --state-dir " + root + "\", 0, False\r\n"
	if got != want {
		t.Fatalf("Startup entry:\n got %q\nwant %q", got, want)
	}
}
