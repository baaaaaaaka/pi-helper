package service

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

const (
	taskRestartCount   = "999"
	taskRestartMinutes = "1"
)

func (m *Manager) wslSuffix() string {
	key := strings.Join([]string{m.cfg.WSLDistro, m.cfg.WSLUser}, "\x00")
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%x", sum[:6])
}

func (m *Manager) taskName() string {
	if m.cfg.WSLDistro == "" {
		return windowsTaskName
	}
	return strings.Join([]string{windowsTaskName, "(WSL", safeWindowsTaskNamePart(m.cfg.WSLDistro, 28),
		safeWindowsTaskNamePart(m.cfg.WSLUser, 20) + ")", m.wslSuffix()}, " ")
}

type taskCommand struct {
	path string
	args []string
	dir  string
}

func (m *Manager) taskCommand(spec Spec) taskCommand {
	if m.cfg.WSLDistro != "" {
		args := append(m.wslArgs(spec, spec.Environment), spec.Executable)
		return taskCommand{path: "wsl.exe", args: append(args, daemonArgs()...)}
	}
	if len(spec.Environment) == 0 {
		return taskCommand{path: spec.Executable, args: daemonArgs(), dir: spec.WorkingDir}
	}
	var script strings.Builder
	for _, entry := range environmentEntries(spec.Environment) {
		key, value, _ := strings.Cut(entry, "=")
		fmt.Fprintf(&script, "$env:%s=%s; ", key, powershellSingleQuote(value))
	}
	script.WriteString("& " + powershellSingleQuote(spec.Executable) + " daemon run; exit $LASTEXITCODE")
	return taskCommand{path: "powershell.exe", args: encodedPowerShell(script.String()), dir: spec.WorkingDir}
}

func (m *Manager) wslArgs(spec Spec, env map[string]string) []string {
	// A login shell can reject unquoted proxy globs before the daemon starts.
	args := []string{"-d", m.cfg.WSLDistro, "-u", m.cfg.WSLUser, "--cd", spec.WorkingDir, "--exec", "env"}
	return append(args, environmentEntries(env)...)
}

func buildWindowsTaskXML(command taskCommand, user string) string {
	var b strings.Builder
	b.WriteString("<Task version=\"1.4\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\n")
	b.WriteString("  <RegistrationInfo><Description>Pi Helper Teams bridge</Description></RegistrationInfo>\n")
	b.WriteString("  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>" + xmlEscape(user) + "</UserId></LogonTrigger></Triggers>\n")
	b.WriteString("  <Principals><Principal id=\"Author\"><UserId>" + xmlEscape(user))
	b.WriteString("</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>\n")
	b.WriteString("  <Settings>\n")
	b.WriteString("    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>\n")
	b.WriteString("    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>\n")
	b.WriteString("    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>\n")
	b.WriteString("    <AllowHardTerminate>true</AllowHardTerminate>\n")
	b.WriteString("    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>\n")
	b.WriteString("    <StartWhenAvailable>true</StartWhenAvailable>\n")
	b.WriteString("    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>\n")
	b.WriteString("    <Hidden>true</Hidden><Enabled>false</Enabled>\n")
	b.WriteString("    <RestartOnFailure><Interval>PT" + taskRestartMinutes + "M</Interval><Count>" + taskRestartCount + "</Count></RestartOnFailure>\n")
	b.WriteString("  </Settings><Actions Context=\"Author\"><Exec>\n")
	b.WriteString("    <Command>" + xmlEscape(command.path) + "</Command>\n")
	b.WriteString("    <Arguments>" + xmlEscape(windowsCommandLine(command.args)) + "</Arguments>\n")
	if command.dir != "" {
		b.WriteString("    <WorkingDirectory>" + xmlEscape(command.dir) + "</WorkingDirectory>\n")
	}
	b.WriteString("  </Exec></Actions></Task>\n")
	return b.String()
}

func buildStartupVBS(args []string) string {
	line := "wsl.exe " + windowsCommandLine(args)
	return "CreateObject(\"WScript.Shell\").Run \"" + strings.ReplaceAll(line, "\"", "\"\"") + "\", 0, False\r\n"
}

func encodedPowerShell(script string) []string {
	utf := utf16.Encode([]rune(script))
	bytes := make([]byte, len(utf)*2)
	for i, c := range utf {
		binary.LittleEndian.PutUint16(bytes[i*2:], c)
	}
	return []string{"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", base64.StdEncoding.EncodeToString(bytes)}
}

func windowsQuoteArg(s string) string {
	if s == "" {
		return `""`
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return r <= ' ' || r == '"'
	}) == -1 {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for _, r := range s {
		switch r {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, backslashes*2+1))
			b.WriteRune(r)
			backslashes = 0
		default:
			if backslashes > 0 {
				b.WriteString(strings.Repeat(`\`, backslashes))
				backslashes = 0
			}
			b.WriteRune(r)
		}
	}
	if backslashes > 0 {
		b.WriteString(strings.Repeat(`\`, backslashes*2))
	}
	b.WriteByte('"')
	return b.String()
}

func windowsCommandLine(args []string) string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, windowsQuoteArg(arg))
	}
	return strings.Join(quoted, " ")
}

func powershellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func safeWindowsTaskNamePart(value string, max int) string {
	value = strings.TrimSpace(value)
	if value == "" {
		value = "default"
	}
	var b strings.Builder
	lastUnderscore := false
	for _, r := range value {
		if validTaskNameRune(r) {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "default"
	}
	if max > 0 && len(out) > max {
		out = out[:max]
		out = strings.TrimRight(out, "_")
		if out == "" {
			out = "default"
		}
	}
	return out
}

func validTaskNameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-@", r)
}
