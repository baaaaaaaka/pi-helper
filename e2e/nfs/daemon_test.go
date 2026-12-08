//go:build linux

package nfs

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
	"github.com/baaaaaaaka/pi-helper/internal/app"
	"github.com/baaaaaaaka/pi-helper/internal/core/lease"
)

const graphPort = "18080"

func TestDaemonFixture(t *testing.T) {
	root, role := scenario(t)
	switch role {
	case "graph":
		g := fakegraph.New(fakegraph.Options{})
		t.Cleanup(g.Close)
		prepareDaemonEnv(t, root, g)
		serveGraph(t, net.JoinHostPort("", graphPort), g.URL())
	case "relay":
		serveGraph(t, net.JoinHostPort("127.0.0.1", graphPort), "http://host-a:"+graphPort)
	default:
		t.Fatalf("unknown role %q", role)
	}
}

func prepareDaemonEnv(t *testing.T, root string, g *fakegraph.Server) {
	t.Helper()
	e := harness.NewEnv(t, g)
	var env strings.Builder
	for key, value := range e.Vars {
		switch key {
		case "XDG_RUNTIME_DIR", "XDG_CACHE_HOME":
			continue
		}
		t.Setenv(key, value)
		fmt.Fprintf(&env, "%s=%s\x00", key, value)
	}
	cfg, err := app.ResolveTeams(e.Vars["PIH_STATE_DIR"], harness.MachineLabel)
	check(t, err)
	if cfg == nil {
		t.Fatal("missing fake Teams config")
	}
	check(t, os.WriteFile(filepath.Join(root, "anchor"), []byte(cfg.Anchor), 0600))
	check(t, os.WriteFile(filepath.Join(root, "env"), []byte(env.String()), 0600))
}

func serveGraph(t *testing.T, listen, target string) {
	t.Helper()
	u, err := url.Parse(target)
	check(t, err)
	server := &http.Server{Handler: httputil.NewSingleHostReverseProxy(u), ReadHeaderTimeout: 5 * time.Second}
	ln, err := net.Listen("tcp4", listen)
	check(t, err)
	fmt.Println("Graph listener ready")
	check(t, server.Serve(ln))
}

func TestDaemonLease(t *testing.T) {
	root, host := scenario(t)
	anchor, err := os.ReadFile(filepath.Join(root, "anchor"))
	check(t, err)
	in, err := lease.Read(string(anchor))
	check(t, err)
	if in.Current.Host != host || in.Head.State != lease.Active || in.HeadGen != in.CurrentGen || in.Head.PID <= 0 {
		t.Fatalf("no active owner on %s: %+v", host, in)
	}
	fmt.Printf("daemon owner %d %d %s\n", in.Head.PID, in.HeadGen, in.DB)
}
