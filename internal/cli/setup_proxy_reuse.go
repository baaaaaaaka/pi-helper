package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel/teams/sqlitestate"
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
	if err != nil || profile.ID == "" {
		return config.Profile{}, err
	}
	reuse, err := terminal(cmd).YesNo(fmt.Sprintf("Reuse the existing cxp SSH proxy profile %q?", profile.Name), "n")
	if err != nil || !reuse {
		return config.Profile{}, err
	}
	return profile, nil
}

func readCxpSSHProfile(ctx context.Context, path string) (profile config.Profile, err error) {
	db, err := sqlitestate.Open(path, true)
	if errors.Is(err, os.ErrNotExist) {
		return profile, nil
	}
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
