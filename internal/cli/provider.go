package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/provider"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/secrets"
	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/baaaaaaaka/pi-helper/node/pih-control"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func (r *cliRuntime) providerManager() *provider.Manager {
	return r.providerManagerWithProbe(r.probe)
}

func (r *cliRuntime) providerManagerWithProbe(probe provider.GenerateProbe) *provider.Manager {
	return provider.New(provider.Options{
		ConfigPath: r.configPath, ModelsPath: filepath.Join(r.agentDir, "models.json"),
		Secrets: secrets.New(filepath.Join(filepath.Dir(r.configPath), "secrets.sqlite")),
		Fetch:   r.fetchPackage, Transport: r.transport, Generate: probe,
	})
}

func (r *cliRuntime) fetchPackage(ctx context.Context, source string) ([]byte, error) {
	path, err := localPackagePath(source)
	if err != nil {
		return nil, err
	}
	if path != "" {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return provider.ReadLocalPackage(path)
	}
	if !strings.HasPrefix(source, "git+https://") && !strings.HasSuffix(source, ".git") {
		return provider.HTTPSource(r.transport)(ctx, source)
	}
	return r.fetchGitPackage(ctx, source)
}

func (r *cliRuntime) fetchGitPackage(ctx context.Context, source string) (_ []byte, err error) {
	addr := strings.TrimPrefix(source, "git+")
	if !strings.HasPrefix(addr, "https://") {
		return nil, errors.New("provider Git package requires an HTTPS repository")
	}
	if _, err := provider.Origin(addr); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "pih-provider-*")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	clone := exec.CommandContext(ctx, "git", "-c", "http.followRedirects=false", "-c", "protocol.allow=never",
		"-c", "protocol.https.allow=always", "clone", "--depth=1", "--bare", "--", addr, dir)
	clone.Env = append(clone.Environ(), proxyEnv(r.proxyURL)...)
	clone.Env = append(clone.Env, "GIT_TERMINAL_PROMPT=0")
	details := newPiOutput()
	clone.Stderr = details
	if err := clone.Run(); err != nil {
		return nil, errors.Join(fmt.Errorf("fetch provider repository: %w", err), ctx.Err())
	}
	show := exec.CommandContext(ctx, "git", "-C", dir, "show", "HEAD:manifest.json")
	output := newPiOutput()
	show.Stdout = output
	if err := show.Run(); err != nil {
		return nil, fmt.Errorf("read manifest.json from provider repository: %w", err)
	}
	return output.Bytes(), nil
}

func (r *cliRuntime) addProvider(ctx context.Context, t setup.Terminal, source string) error {
	path, err := localPackagePath(source)
	if err != nil {
		return err
	}
	if path != "" {
		source = path
	}
	manager := r.providerManager()
	fetchCtx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	plan, err := manager.Prepare(fetchCtx, source)
	if err != nil {
		return err
	}
	a := plan.Approval()
	if err := approveProvider(t, a); err != nil {
		return err
	}
	if len(a.ProxyModels) > 0 && r.proxyURL == "" {
		return errors.New("this provider package requires an SSH proxy; run `pih init`")
	}
	key, err := providerKey(t, plan)
	if err != nil {
		return err
	}
	if err := r.prepareProviderWrite(); err != nil {
		return err
	}
	probeCtx, stop := context.WithTimeout(ctx, requestLimit)
	defer stop()
	if _, err := manager.Add(probeCtx, plan, key); err != nil {
		return err
	}
	return t.Print("Installed provider %s (%s).\n", a.Provider, a.Version)
}

func approveProvider(t setup.Terminal, a provider.Approval) error {
	if err := t.Print("Provider %s (%s) will send its key to:\n", a.Provider, a.Version); err != nil {
		return err
	}
	for _, origin := range a.Origins {
		if err := t.Print("  %s\n", origin); err != nil {
			return err
		}
	}
	if len(a.ProxyModels) > 0 {
		if err := t.Print("Models requiring the SSH proxy: %s\n", strings.Join(a.ProxyModels, ", ")); err != nil {
			return err
		}
	}
	yes, err := t.YesNo("Approve these addresses?", "n")
	if err != nil {
		return err
	}
	if !yes {
		return setup.ErrDeclined
	}
	return nil
}

func providerKey(t setup.Terminal, plan provider.Plan) (string, error) {
	key, imported, err := plan.ImportKey(os.LookupEnv)
	if imported {
		return key, nil
	}
	if err != nil {
		if printErr := t.Print("Could not import the provider key: %v\n", err); printErr != nil {
			return "", errors.Join(err, printErr)
		}
	}
	f, ok := t.In.(*os.File)
	if !ok || !isTerminalFile(f) {
		return "", errors.New("provider key input requires an interactive terminal")
	}
	if err := t.Print("%s\nAPI key: ", plan.Approval().Secret.Hint); err != nil {
		return "", err
	}
	data, err := term.ReadPassword(int(f.Fd()))
	printErr := t.Print("\n")
	if err := errors.Join(err, printErr); err != nil {
		return "", err
	}
	return string(data), nil
}

func (r *cliRuntime) prepareProviderWrite() error {
	if err := os.MkdirAll(r.agentDir, 0700); err != nil {
		return err
	}
	return r.writeProxy(func(s *config.Store) error {
		_, err := s.Load()
		return err
	})
}

func (r *cliRuntime) probe(ctx context.Context, target provider.ProbeModel) (err error) {
	if target.Model.RequiresProxy && r.proxyURL == "" {
		return errors.New("provider probe requires an SSH proxy")
	}
	path, err := egressScript("egress-probe.ts")
	if err != nil {
		return err
	}
	data, err := json.Marshal(target)
	if err != nil {
		return err
	}
	address, stop, err := r.connectProxy()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()) }()
	child := exec.CommandContext(ctx, r.node, nodecache.PiGCFlag, path)
	child.Env = append(child.Environ(), "PIH_PI_ENTRY="+r.entry, "PIH_CONNECT_PROXY="+address)
	nodecache.SetUser(child, r.entry)
	child.Stdin = bytes.NewReader(data)
	if err := child.Run(); err != nil {
		return errors.Join(fmt.Errorf("Pi generation probe failed: %w", err), ctx.Err())
	}
	return nil
}

func newProviderCmd(o *rootOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "provider", Short: "Manage Pi provider packages"}
	cmd.AddCommand(
		&cobra.Command{Use: "add <source>", Short: "Install and verify a provider package", Args: cobra.ExactArgs(1), RunE: o.providerAdd},
		&cobra.Command{Use: "sync <provider>", Short: "Sync an installed provider package", Args: cobra.ExactArgs(1), RunE: o.providerSync},
		&cobra.Command{Use: "status <provider>", Short: "Show provider package status", Args: cobra.ExactArgs(1), RunE: o.providerStatus},
	)
	return cmd
}

func (o *rootOptions) providerAdd(cmd *cobra.Command, args []string) error {
	if !interactive(cmd) {
		return errors.New("provider approval requires an interactive terminal")
	}
	return o.withPi(cmd, func(r *cliRuntime) error {
		if err := r.addProvider(cmd.Context(), terminal(cmd), args[0]); err != nil {
			return err
		}
		return r.setupFlow(cmd).TeamsDefault(cmd.Context(), terminal(cmd))
	})
}

func (o *rootOptions) providerSync(cmd *cobra.Command, args []string) error {
	return o.withPi(cmd, func(r *cliRuntime) error {
		ctx, cancel := context.WithTimeout(cmd.Context(), requestLimit)
		defer cancel()
		_, err := r.providerManager().Sync(ctx, args[0])
		return err
	})
}

func (o *rootOptions) providerStatus(cmd *cobra.Command, args []string) error {
	r, err := o.runtime()
	if err != nil {
		return err
	}
	s, err := r.providerManager().Status(cmd.Context(), args[0])
	if err != nil {
		return err
	}
	return writeLine(cmd, "%s (%s)\n%s", s.Provider, s.Version, s.Notice)
}

func newSecretCmd(o *rootOptions) *cobra.Command {
	cmd := &cobra.Command{Use: "secret", Short: "Resolve Pi provider credentials"}
	cmd.AddCommand(&cobra.Command{Use: "get <name>", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		r, err := o.runtime()
		if err != nil {
			return err
		}
		return r.providerManager().SecretGet(cmd.Context(), args, cmd.OutOrStdout())
	}})
	return cmd
}

func (o *rootOptions) withPi(cmd *cobra.Command, work func(*cliRuntime) error) (err error) {
	r, err := o.runtime()
	if err != nil {
		return err
	}
	r.progress = cmd.ErrOrStderr()
	defer r.transport.CloseIdleConnections()
	cfg, err := o.readConfig()
	if err != nil {
		return err
	}
	stop, err := r.chooseProxy(cmd, cfg, "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()) }()
	closePi, err := r.openPi(cmd.Context())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closePi()) }()
	return work(r)
}
