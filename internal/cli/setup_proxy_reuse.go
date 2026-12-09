package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/spf13/cobra"
)

const cxpSSHArgumentLimit = 128

func offerCxpProxy(cmd *cobra.Command) (config.Profile, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return config.Profile{}, err
	}
	profile, err := readCxpSSHProfile(cmd.Context(), filepath.Join(base, "codex-proxy", "config.sqlite"))
	if err != nil {
		// cxp owns that file and may use a newer format; an unreadable copy only
		// means there is nothing to offer, never a failed setup.
		fmt.Fprintf(cmd.ErrOrStderr(), "Skipping the cxp proxy profile: %v\n", err)
		return config.Profile{}, nil
	}
	if profile.ID == "" {
		return config.Profile{}, nil
	}
	reuse, err := terminal(cmd).YesNo(fmt.Sprintf("Reuse the existing cxp SSH proxy profile %q?", profile.Name), "n")
	if err != nil || !reuse {
		return config.Profile{}, err
	}
	return profile, nil
}

func readCxpSSHProfile(ctx context.Context, path string) (profile config.Profile, err error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return profile, nil
	}
	// Opened read-only without pih's publication check: the file belongs to cxp,
	// whose marker differs from pih's.
	db, err := openCxpReadOnly(path)
	if err != nil {
		return profile, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var created string
	err = db.QueryRowContext(ctx, "SELECT id,name,host,port,user,route_target_host,route_target_port,created_at FROM profiles ORDER BY position,id LIMIT 1").
		Scan(&profile.ID, &profile.Name, &profile.Host, &profile.Port, &profile.User, &profile.RouteTargetHost, &profile.RouteTargetPort, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return profile, nil
	}
	if err != nil {
		return profile, err
	}
	if created != "" {
		profile.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return profile, err
		}
	}
	profile.SSHArgs, err = readCxpSSHArgs(ctx, db, profile.ID)
	return profile, err
}

func openCxpReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(abs)
	if len(slash) >= 2 && slash[1] == ':' {
		slash = "/" + slash
	}
	return sql.Open("sqlite", (&url.URL{Scheme: "file", Path: slash, RawQuery: "mode=ro"}).String())
}

func readCxpSSHArgs(ctx context.Context, db *sql.DB, id string) (args []string, err error) {
	rows, err := db.QueryContext(ctx, "SELECT value FROM ssh_args WHERE profile_id=? ORDER BY position LIMIT ?", id, cxpSSHArgumentLimit+1)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() && len(args) <= cxpSSHArgumentLimit {
		var arg string
		if err := rows.Scan(&arg); err != nil {
			return nil, err
		}
		args = append(args, arg)
	}
	if len(args) > cxpSSHArgumentLimit {
		return nil, fmt.Errorf("cxp proxy profile exceeds %d SSH arguments", cxpSSHArgumentLimit)
	}
	return args, rows.Err()
}
