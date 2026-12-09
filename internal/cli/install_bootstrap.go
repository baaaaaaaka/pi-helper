package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/baaaaaaaka/pi-helper/internal/update/self"

	"github.com/spf13/cobra"
)

func newInstallBootstrapCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:    "install-bootstrap <binary> <version> <runtime-archive>",
		Short:  "Select the verified installer release",
		Hidden: true,
		Args:   cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return o.installBootstrap(cmd.Context(), args[0], args[1], args[2])
		},
	}
}

func (o *rootOptions) installBootstrap(ctx context.Context, binary, version, archive string) error {
	store, err := o.runtimeStore()
	if err != nil {
		return err
	}
	install := store.Install
	if _, err := currentRuntime(ctx, store, runtime.GOARCH); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if errors.Is(err, self.ErrCorruptBoot) {
		install = store.RepairBoot
	} else if err != nil {
		return err
	}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(archive) {
		return errors.New("installer requires absolute artifact paths")
	}
	if err := store.InstallBundle(ctx, version, archive); err != nil {
		return err
	}
	config, err := o.path()
	if err != nil {
		return err
	}
	_, err = install(ctx, binary, version, verifyRuntimeConfig(config))
	return err
}
