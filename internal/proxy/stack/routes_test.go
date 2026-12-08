package stack

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/hoststate"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/manager"
)

func TestStartContextAppliesHostRoutes(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer origin.Close()
	routes, err := localproxy.CompileHostRules([]localproxy.HostRule{
		{Host: "127.0.0.1", Match: localproxy.ExactHost, Route: localproxy.DirectRoute},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := StartContext(ctx, config.Profile{Host: "ssh.example", Port: 22, User: "alice"}, "host-routes", Options{
		Routes:        routes,
		HostObserver:  hoststate.NewChannelObserver(1),
		ProbeInterval: time.Hour,
		newTunnel: func(_ config.Profile, port int) (tunnelProcess, error) {
			return newProbeTestTunnel(port, nil), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := st.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()

	hc := manager.HealthClient{}
	if err := hc.CheckHTTPProxyCONNECTContext(ctx, st.HTTPPort, origin.Addr().String()); err != nil {
		t.Fatalf("explicit direct route: %v", err)
	}
	_, port, err := net.SplitHostPort(origin.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	// The fake SOCKS endpoint accepts readiness probes but rejects CONNECT.
	if err := hc.CheckHTTPProxyCONNECTContext(ctx, st.HTTPPort, net.JoinHostPort("localhost", port)); err == nil {
		t.Fatal("unmatched host bypassed the SOCKS endpoint")
	}
}
