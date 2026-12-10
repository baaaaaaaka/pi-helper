package cli

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/limitbuffer"
	"github.com/baaaaaaaka/pi-helper/internal/provider"
	"github.com/baaaaaaaka/pi-helper/internal/setup"
	"github.com/baaaaaaaka/pi-helper/node/pih-control"
	"github.com/gofrs/flock"
	"github.com/spf13/cobra"
)

//go:embed pi-setup.mjs
var piSetupScript string

const maxPiOutput = 4 << 20

func newPiOutput() *limitbuffer.Buffer {
	return limitbuffer.New(maxPiOutput, "Pi response exceeds output limit")
}

func (r *cliRuntime) inventory(ctx context.Context, action string) (setup.Inventory, error) {
	var inv setup.Inventory
	if err := r.piJSON(ctx, &inv, action); err != nil {
		return inv, err
	}
	if len(inv.Models) == 0 {
		return inv, nil
	}
	hints := make(map[string]provider.ModelHints)
	manager := r.providerManager()
	policies, err := manager.Policies(ctx)
	if err != nil {
		return inv, err
	}
	for _, policy := range policies {
		h, err := manager.ModelHints(ctx, policy.Provider)
		if err != nil {
			return inv, err
		}
		hints[policy.Provider] = h
	}
	for i := range inv.Models {
		m := &inv.Models[i]
		h := hints[m.Provider]
		m.Suggested = h.DefaultModel == m.ID
		m.Recommended = slices.Contains(h.Recommended, m.ID) || m.Suggested
		if h.DefaultModel == m.ID && slices.Contains(m.Levels, string(h.DefaultThinkingLevel)) {
			m.Preferred = string(h.DefaultThinkingLevel)
		}
	}
	return inv, nil
}

func (r *cliRuntime) saveDefault(ctx context.Context, m setup.Model, level string) (err error) {
	if err := os.MkdirAll(r.agentDir, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(r.agentDir, "settings.pih-setup.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	if !locked {
		return errors.New("Pi defaults are being saved by another pih process")
	}
	return r.piJSON(ctx, nil, "save", m.Provider, m.ID, level)
}

func (r *cliRuntime) piJSON(ctx context.Context, dest any, args ...string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	flags, env, stop, err := r.piEgress(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()) }()
	flags = append(flags, "--input-type=module", "--eval", piSetupScript, "--", r.entry, r.agentDir)
	cmd := exec.CommandContext(ctx, r.node, append(flags, args...)...)
	cmd.Env = append(cmd.Environ(), env...)
	nodecache.SetUser(cmd, r.entry)
	out, stderr := newPiOutput(), newPiOutput()
	cmd.Stdout, cmd.Stderr = out, stderr
	if err := cmd.Run(); err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return errors.Join(fmt.Errorf("Pi setup: %w\n%s", err, detail), ctx.Err())
		}
		return errors.Join(fmt.Errorf("Pi setup: %w", err), ctx.Err())
	}
	if dest == nil {
		return nil
	}
	return json.Unmarshal(out.Bytes(), dest)
}

func newPiLaunchCmd(o *rootOptions) *cobra.Command {
	return &cobra.Command{Use: "pi-launch", Hidden: true, DisableFlagParsing: true, RunE: o.launchPi}
}

func (o *rootOptions) launchPi(cmd *cobra.Command, args []string) error {
	return o.withRoute(cmd.Context(), func(r *cliRuntime) (err error) {
		r.progress = cmd.ErrOrStderr()
		closePi, err := r.openManagedPi(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, closePi()) }()
		return r.runPiLauncher(cmd, args)
	})
}

func (r *cliRuntime) runPiLauncher(cmd *cobra.Command, args []string) error {
	script, err := piRuntimeScript("pi-launcher")
	if err != nil {
		return err
	}
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("Pi launcher: %w", err)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return r.runPiScript(cmd, script, args, "PIH_PI_ENTRY="+r.entry, "PIH_CLI_PATH="+self)
}

func (r *cliRuntime) runPi(cmd *cobra.Command, args []string) error {
	return r.runPiScript(cmd, r.cli, args)
}

func (r *cliRuntime) runPiScript(cmd *cobra.Command, script string, args []string, extraEnv ...string) (err error) {
	flags, env, stop, err := r.piEgress(cmd.Context())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()) }()
	child := exec.CommandContext(cmd.Context(), r.node, append(append(flags, script), args...)...)
	child.Env = append(append(child.Environ(), env...), extraEnv...)
	nodecache.SetUser(child, r.entry)
	child.Stdin, child.Stdout, child.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	return child.Run()
}

func (r *cliRuntime) piEgress(ctx context.Context) ([]string, []string, func() error, error) {
	p := r.providerManager()
	policies, err := p.Policies(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	flags := []string{nodecache.PiGCFlag}
	env := []string{"PI_CODING_AGENT_DIR=" + r.agentDir, "PIH_CONFIG=" + r.configPath}
	if len(policies) == 0 && r.proxyURL == "" {
		return flags, env, func() error { return nil }, nil
	}
	if err := r.checkProxyRequirements(ctx, p, policies); err != nil {
		return nil, nil, nil, err
	}
	path, err := egressScript("egress-preload.ts")
	if err != nil {
		return nil, nil, nil, err
	}
	data, err := json.Marshal(policies)
	if err != nil {
		return nil, nil, nil, err
	}
	address, stop, err := r.connectProxy()
	if err != nil {
		return nil, nil, nil, err
	}
	env = append(env, proxyEnv(address)...)
	env = append(env, "PIH_PI_ENTRY="+r.entry, "PIH_CONNECT_PROXY="+address, "PIH_PROVIDER_POLICIES="+string(data))
	return append(flags, "--import", nodeFileURL(path)), env, stop, nil
}

func nodeFileURL(path string) string {
	path = filepath.ToSlash(path)
	u := url.URL{Scheme: "file", Path: path}
	if server, rest, ok := strings.Cut(strings.TrimPrefix(path, "//"), "/"); strings.HasPrefix(path, "//") && ok && server != "" {
		u.Host, u.Path = server, "/"+rest
	} else if !strings.HasPrefix(path, "/") {
		u.Path = "/" + path
	}
	return u.String()
}

func (r *cliRuntime) checkProxyRequirements(ctx context.Context, manager *provider.Manager, policies []provider.Policy) error {
	if r.proxyURL != "" {
		return nil
	}
	for _, policy := range policies {
		hints, err := manager.ModelHints(ctx, policy.Provider)
		if err != nil {
			return err
		}
		if len(hints.ProxyModels) > 0 {
			return fmt.Errorf("provider %s requires an SSH proxy; run \x60pih init\x60", policy.Provider)
		}
	}
	return nil
}

func bundledNodeRoot() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	root := filepath.Join(filepath.Dir(exe), "node")
	if info, err := os.Stat(filepath.Join(root, "pih-control", "src", "egress-preload.ts")); err == nil && info.Mode().IsRegular() {
		return root
	}
	return ""
}

func piRuntimeScript(module string) (string, error) {
	root := bundledNodeRoot()
	if root == "" {
		root = "node"
		if control := os.Getenv("PIH_EGRESS_DIR"); control != "" {
			root = filepath.Join(control, "..", "..")
		}
	}
	return filepath.Abs(filepath.Join(root, module, "src", "main.ts"))
}

func egressScript(name string) (string, error) {
	root := os.Getenv("PIH_EGRESS_DIR")
	if bundled := bundledNodeRoot(); bundled != "" {
		root = filepath.Join(bundled, "pih-control", "src")
	}
	if root == "" {
		root = filepath.Join("node", "pih-control", "src")
	}
	path, err := filepath.Abs(filepath.Join(root, name))
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		return "", errors.New("Pi egress script is unavailable; set PIH_EGRESS_DIR to the installed pih-control source directory")
	}
	return path, nil
}
