package service

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/term"
)

type UACPolicy uint8

const (
	AskUAC UACPolicy = iota
	SkipUAC
	ApproveUAC
)

type Prompt struct {
	Policy UACPolicy
	In     io.Reader
	Out    io.Writer
}

const noticeRule = "============================================================"
const maxPromptBytes = 256

func confirmUAC(prompt Prompt) (bool, error) {
	if prompt.Policy == SkipUAC {
		return false, nil
	}
	out := prompt.Out
	if out == nil {
		out = io.Discard
	}
	if _, err := fmt.Fprintln(out, "\n"+noticeRule+"\nNEXT STEP: TYPE yes TO CONTINUE\n"+noticeRule+
		"\nWindows needs permission to create or repair the current-user Scheduled Task.\n"+
		"The task targets only the current Windows user and uses least privilege."); err != nil {
		return false, err
	}
	if prompt.Policy == ApproveUAC {
		_, err := fmt.Fprint(out, "UAC prompt approved by --yes.\n"+noticeRule+"\n\n")
		return err == nil, err
	}
	return promptForUAC(prompt.In, out)
}

func promptForUAC(in io.Reader, out io.Writer) (bool, error) {
	if in == nil {
		in = os.Stdin
	}
	if _, err := fmt.Fprint(out, "\nType yes and press Enter: "); err != nil {
		return false, err
	}
	if file, ok := in.(*os.File); ok && !term.IsTerminal(int(file.Fd())) {
		_, err := fmt.Fprintln(out, "UAC prompt was not confirmed because stdin is non-interactive.\n"+noticeRule)
		return false, err
	}
	scanner := bufio.NewScanner(io.LimitReader(in, maxPromptBytes))
	scanner.Split(bufio.ScanWords)
	confirmed := scanner.Scan() && (strings.EqualFold(scanner.Text(), "yes") || strings.EqualFold(scanner.Text(), "y"))
	message := "\n"
	if !confirmed {
		message += "UAC prompt was not confirmed.\n"
	}
	_, err := fmt.Fprintln(out, message+noticeRule)
	return confirmed, errors.Join(scanner.Err(), err)
}

func printStartupFallback(out io.Writer, reason error) error {
	if out == nil {
		return nil
	}
	_, err := fmt.Fprintf(out, "\n%s\nNOTICE: USING WINDOWS STARTUP FALLBACK\n%s\n%s\n", noticeRule, noticeRule, reason)
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(out, "Installing a one-shot Windows Startup entry that starts the Linux-side local supervisor at login instead.\n"+noticeRule+"\n\n")
	return err
}

func (m *Manager) startupPathPowerShell() string {
	return "$startup=[Environment]::GetFolderPath('Startup'); " +
		"if ([string]::IsNullOrWhiteSpace($startup)) { throw 'Windows Startup folder is unavailable' }; " +
		"$kickPath=Join-Path $startup " + powershellSingleQuote("pih-teams-start-"+m.wslSuffix()+".vbs") + "; "
}

func (m *Manager) startupVBS(spec Spec) string {
	env := make(map[string]string, len(spec.Environment)+1)
	for key, value := range spec.Environment {
		env[key] = value
	}
	env["PIH_TEAMS_STARTUP_KICK"] = "1"
	args := m.wslArgs(spec, env)
	args = append(args, spec.Executable, "teams", "service", "start", "--state-dir", m.cfg.StateDir)
	return buildStartupVBS(args)
}

func (m *Manager) installStartup(ctx context.Context, spec Spec) error {
	if err := m.installLocal(ctx, spec, WSLStartup); err != nil {
		return err
	}

	content := m.startupVBS(spec)
	if len(content) > maxTaskCommandLine {
		return errors.New("pih Startup command line is too long")
	}
	script := m.startupPathPowerShell() + "$content=" + powershellSingleQuote(content) +
		"; if (!(Test-Path -LiteralPath $kickPath) -or (Get-Content -LiteralPath $kickPath -Raw) -cne $content) { Set-Content -LiteralPath $kickPath -Value $content -Encoding Unicode -NoNewline }"
	_, err := m.powerShell(ctx, script)
	return err
}

func (m *Manager) removeStartup(ctx context.Context) error {
	script := m.startupPathPowerShell() + "if (Test-Path -LiteralPath $kickPath) { Remove-Item -LiteralPath $kickPath -Force }"
	_, err := m.powerShell(ctx, script)
	return err
}

func isTeamsServiceWindowsAccessDeniedError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(teamsServiceCommandFailureDetail(err))
	for _, needle := range []string{
		"access is denied",
		"0x80070005",
		"unauthorizedaccessexception",
		"permission denied",
		"permissiondenied",
		"accessdenied",
		"e_accessdenied",
		"拒绝访问",
		"存取被拒",
		"zugriff verweigert",
		"acceso denegado",
		"accès refusé",
		"accesso negato",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func isTeamsServiceWindowsScheduledTasksUnavailableError(err error) bool {
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	if err == nil {
		return false
	}
	lower := strings.ToLower(teamsServiceCommandFailureDetail(err))
	for _, needle := range []string{
		"register-scheduledtask' is not recognized",
		"get-scheduledtask' is not recognized",
		"scheduledtasks module could not be loaded",
		"the task scheduler service is not available",
		"the service has not been started",
		"module 'scheduledtasks' could not be loaded",
		"no valid module file was found",
		"not recognized as the name of a cmdlet",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func teamsServiceCommandFailureDetail(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(err.Error())
	if idx := strings.Index(text, " failed: "); idx >= 0 {
		if detail := strings.TrimSpace(text[idx+len(" failed: "):]); detail != "" {
			if firstNewline := strings.Index(detail, "\n"); firstNewline >= 0 {
				if commandOutput := strings.TrimSpace(detail[firstNewline+1:]); commandOutput != "" {
					return commandOutput
				}
			}
			return detail
		}
	}
	return text
}
