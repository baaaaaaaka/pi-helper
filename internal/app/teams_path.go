package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel/teams/sqlitestate"
)

type TeamsPathMode string

const (
	AccountDefault    TeamsPathMode = "account-default"
	ExplicitPath      TeamsPathMode = "explicit"
	maxTeamsPathBytes               = 64 << 10
	shellPathTimeout                = 15 * time.Second
)

type TeamsPathPolicy struct {
	Mode        TeamsPathMode
	Path, Shell string
}

const teamsPathSchema = `CREATE TABLE IF NOT EXISTS teams_path (
	id INTEGER PRIMARY KEY CHECK(id = 1),
	mode TEXT NOT NULL CHECK(mode IN ('account-default','explicit')),
	path TEXT NOT NULL,
	shell TEXT NOT NULL
)`

func TeamsPathConfig(config string) string {
	return strings.TrimSuffix(config, filepath.Ext(config)) + ".teams-path.sqlite"
}

func LoadTeamsPath(ctx context.Context, path string) (policy TeamsPathPolicy, err error) {
	db, err := sqlitestate.Open(path, true)
	if errors.Is(err, os.ErrNotExist) {
		return TeamsPathPolicy{Mode: AccountDefault}, nil
	}
	if err != nil {
		return policy, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var table string
	err = db.QueryRowContext(ctx, "SELECT name FROM sqlite_schema WHERE type='table' AND name='teams_path'").Scan(&table)
	if errors.Is(err, sql.ErrNoRows) {
		return TeamsPathPolicy{Mode: AccountDefault}, nil
	}
	if err != nil {
		return policy, err
	}
	return teamsPathRow(db.QueryRowContext(ctx, "SELECT mode,path,shell FROM teams_path WHERE id=1"))
}

func teamsPathRow(row *sql.Row) (policy TeamsPathPolicy, err error) {
	err = row.Scan(&policy.Mode, &policy.Path, &policy.Shell)
	return policy, err
}

func UpdateTeamsPath(ctx context.Context, path string, change func(*TeamsPathPolicy)) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	db, err := sqlitestate.Open(path, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if e := tx.Rollback(); !errors.Is(e, sql.ErrTxDone) {
			err = errors.Join(err, e)
		}
	}()
	if _, err := tx.ExecContext(ctx, teamsPathSchema); err != nil {
		return err
	}
	before, err := teamsPathRow(tx.QueryRowContext(ctx, "SELECT mode,path,shell FROM teams_path WHERE id=1"))
	if errors.Is(err, sql.ErrNoRows) {
		before = TeamsPathPolicy{Mode: AccountDefault}
	} else if err != nil {
		return err
	}
	after := before
	change(&after)
	if err := validateTeamsPath(after); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO teams_path(id,mode,path,shell) VALUES(1,?,?,?)
		ON CONFLICT(id) DO UPDATE SET mode=excluded.mode,path=excluded.path,shell=excluded.shell
		WHERE (mode,path,shell) IS NOT (excluded.mode,excluded.path,excluded.shell)`, after.Mode, after.Path, after.Shell); err != nil {
		return err
	}
	return tx.Commit()
}

func validateTeamsPath(policy TeamsPathPolicy) error {
	if policy.Mode != AccountDefault && policy.Mode != ExplicitPath {
		return fmt.Errorf("unknown Teams Pi PATH mode %q", policy.Mode)
	}
	if policy.Mode == ExplicitPath && policy.Path == "" {
		return errors.New("mode explicit requires a saved PATH; use `pih teams path explicit <PATH>`")
	}
	if len(policy.Path) > maxTeamsPathBytes || strings.ContainsAny(policy.Path, "\x00\r\n") {
		return errors.New("invalid Teams Pi PATH")
	}
	if policy.Shell != "" && (!filepath.IsAbs(policy.Shell) || len(policy.Shell) > maxTeamsPathBytes || strings.ContainsAny(policy.Shell, "\x00\r\n")) {
		return errors.New("shell override must be an absolute path")
	}
	return nil
}

func (policy TeamsPathPolicy) Resolve(ctx context.Context, dir, inherited string) (path, source string, err error) {
	if err := validateTeamsPath(policy); err != nil {
		return "", "", err
	}
	if policy.Mode == ExplicitPath {
		return policy.Path, "explicit-config", nil
	}
	shell := policy.Shell
	if shell == "" {
		shell, err = accountShell(ctx)
		if err != nil {
			return "", "", err
		}
	}
	if shell == "" {
		return inherited, "service-environment", nil
	}
	path, err = shellPath(ctx, dir, shell)
	return path, "account-shell", err
}

// Account database lookup follows the applicable cxp login-shell lookup.
func accountShell(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, shellPathTimeout)
	defer cancel()
	switch runtime.GOOS {
	case "linux":
		out, err := pathCommand(ctx, "", "/usr/bin/getent", "passwd", fmt.Sprint(os.Geteuid()))
		// Containers can run under a UID with no local account entry.
		var exit *exec.ExitError
		if (errors.As(err, &exit) && exit.ExitCode() == 2) || errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("lookup Teams Pi account shell: %w", err)
		}
		fields := strings.Split(strings.TrimSpace(out), ":")
		if len(fields) == 7 {
			return accountShellPath(fields[6])
		}
		return "", errors.New("invalid Teams Pi account entry")
	case "darwin":
		current, err := user.Current()
		if err != nil {
			return "", err
		}
		out, err := pathCommand(ctx, "", "/usr/bin/dscl", "/Search", "-read", "/Users/"+current.Username, "UserShell")
		if err != nil {
			return "", fmt.Errorf("lookup Teams Pi account shell: %w", err)
		}
		_, shell, _ := strings.Cut(out, ":")
		return accountShellPath(strings.TrimSpace(shell))
	default:
		return "", nil
	}
}

func accountShellPath(shell string) (string, error) {
	switch shell {
	case "", "/usr/sbin/nologin", "/sbin/nologin", "/bin/false":
		return "", nil
	}
	if !filepath.IsAbs(shell) {
		return "", fmt.Errorf("unknown Teams Pi account shell %q", shell)
	}
	return shell, nil
}

func shellPath(ctx context.Context, dir, shell string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, shellPathTimeout)
	defer cancel()
	const marker = "\nPIH_PATH:"
	script := "printf '\\nPIH_PATH:%s\\n' \"$PATH\""
	args := []string{"-lc", script}
	switch strings.ToLower(filepath.Base(shell)) {
	case "bash", "zsh", "ksh", "ksh93", "mksh":
		args = []string{"-lic", script}
	case "fish":
		args = []string{"--login", "--interactive", "--command", "printf '\\nPIH_PATH:%s\\n' (string join : -- $PATH)"}
	}
	out, err := pathCommand(ctx, dir, shell, args...)
	if err != nil {
		return "", fmt.Errorf("resolve Teams Pi PATH via %s: %w", shell, err)
	}
	_, result, ok := strings.Cut(out, marker)
	path, _, _ := strings.Cut(result, "\n")
	if !ok || path == "" || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("shell %s returned an invalid PATH", shell)
	}
	return path, nil
}

func pathCommand(ctx context.Context, dir, file string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, file, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	var out pathProbeOutput
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

type pathProbeOutput struct{ bytes.Buffer }

func (b *pathProbeOutput) Write(p []byte) (int, error) {
	if len(p) > maxTeamsPathBytes-b.Len() {
		return 0, errors.New("shell PATH output exceeds limit")
	}
	return b.Buffer.Write(p)
}
