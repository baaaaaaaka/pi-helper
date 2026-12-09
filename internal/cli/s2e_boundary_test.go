package cli

import (
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
	"github.com/baaaaaaaka/pi-helper/internal/tui"
	"github.com/spf13/cobra"
)

func TestS2ENewHostUsesPublishedPolicy(t *testing.T) {
	o, r, host := s2eDaemonPaths(t)
	network, err := o.daemonNetwork(t.Context(), r, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s2eClose(t, network.Close) })
	before, stop, err := network.HostEnv(t.Context())
	s2eClose(t, stop)
	if err != nil || s2eEnv(before, "PIH_PROVIDER_POLICIES") != "" {
		t.Fatalf("initial host environment: %v, %v", before, err)
	}
	if err := r.prepareProviderWrite(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", r.configPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE pih_provider(provider, slot, default_model, default_level);
		CREATE TABLE pih_provider_origin(provider, slot, origin);
		CREATE TABLE pih_provider_model(provider, slot, model, recommended_rank, requires_proxy);
		INSERT INTO pih_provider VALUES('fixture', 0, 'probe', '');
		INSERT INTO pih_provider_origin VALUES('fixture', 0, 'https://example.invalid');
		INSERT INTO pih_provider_model VALUES('fixture', 0, 'probe', NULL, 0);`)
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}

	after, stop, err := network.HostEnv(t.Context())
	s2eClose(t, stop)
	if got := s2eEnv(after, "PIH_PROVIDER_POLICIES"); err != nil || got != `[{"provider":"fixture","origins":["https://example.invalid"]}]` {
		t.Fatalf("new host environment: policies=%s error=%v", got, err)
	}
}

func TestS2ENewHostFollowsHistoryProxyToggle(t *testing.T) {
	o, r, host := s2eDaemonPaths(t)
	if err := r.persistProxyPreference(false); err != nil {
		t.Fatal(err)
	}
	proxy := s2eReusableProxy(t, r)
	network, err := o.daemonNetwork(t.Context(), r, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s2eClose(t, network.Close) })
	cmd := new(cobra.Command)
	cmd.SetContext(t.Context())
	for _, enable := range []bool{true, false} {
		if err := o.toggleHistoryProxy(cmd, tui.ProxyToggleRequested{Enable: enable}); err != nil {
			t.Fatal(err)
		}
		env, stop, err := network.HostEnv(t.Context())
		s2eClose(t, stop)
		if err != nil {
			t.Fatal(err)
		}
		if got := s2eEnv(env, "HTTP_PROXY"); enable && got != proxy || !enable && got != s2eEnv(network.Env, "HTTP_PROXY") {
			t.Fatalf("enabled=%t, new host proxy=%q", enable, got)
		}
	}
}

func s2eDaemonPaths(t *testing.T) (*rootOptions, *cliRuntime, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	o := &rootOptions{configPath: filepath.Join(dir, "config.sqlite")}
	r, err := o.runtime()
	if err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(dir, "pih-host", "src", "main.ts")
	writePiLaunchFixture(t, filepath.Join(dir, "pih-control", "src", "egress-preload.ts"), "", 0o600)
	return o, r, host
}

func s2eReusableProxy(t *testing.T, r *cliRuntime) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != localproxy.HealthPath {
			http.NotFound(w, req)
			return
		}
		if _, err := fmt.Fprint(w, `{"ok":true,"instanceId":"s2e-proxy"}`); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.writeProxy(func(s *config.Store) error {
		profile := config.Profile{ID: "fixture", Name: "fixture", Host: "localhost", Port: 22, User: "test"}
		if err := s.PutProfile(profile); err != nil {
			return err
		}
		return s.PutInstance(config.Instance{ID: "s2e-proxy", ProfileID: profile.ID, Kind: config.InstanceKindDaemon,
			HTTPPort: n, DaemonPID: os.Getpid()})
	}); err != nil {
		t.Fatal(err)
	}
	return server.URL
}

func s2eClose(t *testing.T, close func() error) {
	t.Helper()
	if close != nil {
		if err := close(); err != nil {
			t.Error(err)
		}
	}
}

func s2eEnv(env []string, key string) string {
	prefix := key + "="
	if i := slices.IndexFunc(env, func(line string) bool { return strings.HasPrefix(line, prefix) }); i >= 0 {
		return strings.TrimPrefix(env[i], prefix)
	}
	return ""
}

func TestS2EAttachmentUsesOwnerMount(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "owner-mount")
	local := filepath.Join(root, "submit-mount")
	if err := os.Mkdir(local, 0o700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "fixture.txt")
	localAnchor := filepath.Join(local, "anchor")
	writePiLaunchFixture(t, src, "fixture", 0o600)
	mail, err := exchange.Open(localAnchor)
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	req := engine.CLIRequest{ID: "request", Op: engine.CLISendFile}
	if err := errors.Join(submitMailboxAttachment(mail, localAnchor, req, in, time.Unix(100, 0)), in.Close(), mail.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(local, shared); err != nil {
		t.Fatal(err)
	}
	ownerAnchor := filepath.Join(shared, "anchor")
	mail, err = exchange.Open(ownerAnchor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mail.Close(); err != nil {
			t.Error(err)
		}
	})
	got, ok, err := mail.Request(req.ID)
	if err != nil || !ok {
		t.Fatalf("shared request: %t, %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(teamsStageDir(ownerAnchor, req.ID), "fixture.txt")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(got.File)
	if err != nil || string(data) != "fixture" {
		t.Fatalf("owner read staged attachment: %q, %v", data, err)
	}
}
