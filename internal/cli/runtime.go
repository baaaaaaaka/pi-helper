package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
	"github.com/baaaaaaaka/pi-helper/internal/update/pi"
	"github.com/spf13/cobra"
)

const (
	piPin        = "1.8.0"
	requestLimit = 60 * time.Second
	closeLimit   = 5 * time.Second
)

type cliRuntime struct {
	configPath, agentDir string
	proxyURL             string
	transport            *http.Transport
	progress             io.Writer
	node, entry, cli     string
}

func (o *rootOptions) path() (string, error) {
	if o.configPath != "" {
		return filepath.Abs(o.configPath)
	}
	if path := os.Getenv("PIH_CONFIG"); path != "" {
		return filepath.Abs(path)
	}
	return config.DefaultPath()
}

func newHTTPTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// Detect silently blackholed HTTP/2 connections within ~25 s instead of
	// waiting minutes for the kernel TCP retransmission timeout.
	t.HTTP2 = &http.HTTP2Config{
		SendPingTimeout: 15 * time.Second,
		PingTimeout:     10 * time.Second,
	}
	return t
}

func (o *rootOptions) runtime() (*cliRuntime, error) {
	path, err := o.path()
	if err != nil {
		return nil, err
	}
	dir, err := agentDir()
	if err != nil {
		return nil, err
	}
	return &cliRuntime{configPath: path, agentDir: dir, transport: newHTTPTransport()}, nil
}

func agentDir() (string, error) {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return filepath.Abs(dir)
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".pi", "agent"), err
}

func (r *cliRuntime) piManager() *pi.Manager {
	dir := filepath.Dir(r.configPath)
	transport := &http.Client{Transport: r.transport, Timeout: requestLimit}
	return &pi.Manager{
		Root:     filepath.Join(dir, "pi"),
		Node:     pi.NodeResolver{Assets: assets.New(filepath.Join(dir, "assets"), transport).WithProgress(r.progress, "managed Node.js")},
		NPM:      pi.ExecNPM{Env: proxyEnv(r.proxyURL)},
		Progress: r.progress,
	}
}

func (r *cliRuntime) openPi(ctx context.Context) (func() error, error) {
	if entry := os.Getenv("PIH_PI_ENTRY"); entry != "" {
		node, err := exec.LookPath("node")
		if err != nil {
			return nil, err
		}
		entry, err = filepath.Abs(entry)
		if err != nil {
			return nil, err
		}
		r.node, r.entry = node, entry
		r.cli = filepath.Join(filepath.Dir(entry), "bundle", "cli.js")
		return func() error { return nil }, nil
	}
	return r.openManagedPi(ctx)
}

func (r *cliRuntime) openManagedPi(ctx context.Context) (func() error, error) {
	manager := r.piManager()
	launch, err := manager.AcquireCurrent(ctx)
	if errors.Is(err, os.ErrNotExist) {
		if err := r.repairManagedPi(ctx, manager); err != nil {
			return nil, err
		}
		launch, err = manager.AcquireCurrent(ctx)
	}
	if err != nil {
		return nil, err
	}
	r.node, r.cli = launch.Node, launch.Entry
	r.entry = filepath.Join(filepath.Dir(filepath.Dir(launch.Entry)), "index.js")
	return launch.Close, nil
}

func (r *cliRuntime) repairManagedPi(ctx context.Context, manager *pi.Manager) error {
	if err := configureManagedPiUpdate(r.agentDir); err != nil {
		return fmt.Errorf("configure Pi self-update: %w", err)
	}
	version, err := manager.CurrentVersion()
	if err != nil {
		return err
	}
	if version == "" {
		version = piPin
	}
	_, err = manager.Upgrade(ctx, version)
	return err
}

func (r *cliRuntime) setProxy(address string) error {
	u, err := url.Parse(address)
	if err != nil {
		return err
	}
	r.proxyURL = address
	r.transport.Proxy = func(req *http.Request) (*url.URL, error) {
		host := req.URL.Hostname()
		ip := net.ParseIP(host)
		if host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil, nil
		}
		return u, nil
	}
	return nil
}

func proxyEnv(address string) []string {
	if address == "" {
		return nil
	}
	return []string{"HTTP_PROXY=" + address, "HTTPS_PROXY=" + address, "ALL_PROXY=" + address,
		"http_proxy=" + address, "https_proxy=" + address, "all_proxy=" + address,
		"NO_PROXY=localhost,127.0.0.1,::1", "no_proxy=localhost,127.0.0.1,::1", "NODE_USE_ENV_PROXY=1"}
}

func (r *cliRuntime) connectProxy() (string, func() error, error) {
	if r.proxyURL != "" {
		return r.proxyURL, func() error { return nil }, nil
	}
	p := localproxy.NewHTTPProxy(&net.Dialer{Timeout: requestLimit}, localproxy.Options{})
	address, err := p.Start("127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	return "http://" + address, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), closeLimit)
		defer cancel()
		return p.Close(ctx)
	}, nil
}

func (r *cliRuntime) run(cmd *cobra.Command, args []string) error {
	proc := exec.CommandContext(cmd.Context(), args[0], args[1:]...)
	proc.Env = append(proc.Environ(), proxyEnv(r.proxyURL)...)
	proc.Stdin, proc.Stdout, proc.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	return proc.Run()
}

func writeLine(out *cobra.Command, format string, args ...any) error {
	_, err := fmt.Fprintf(out.OutOrStdout(), format+"\n", args...)
	return err
}

func (o *rootOptions) withRoutedHTTP(ctx context.Context, work func(*http.Client) error) error {
	return o.withRoute(ctx, func(r *cliRuntime) error {
		return work(&http.Client{Transport: r.transport, Timeout: requestLimit})
	})
}

func (o *rootOptions) withRoute(ctx context.Context, work func(*cliRuntime) error) (err error) {
	r, err := o.runtime()
	if err != nil {
		return err
	}
	defer r.transport.CloseIdleConnections()
	cfg, err := o.readConfig()
	if err != nil {
		return err
	}
	stop, err := r.route(ctx, cfg, "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()) }()
	return work(r)
}
