package localproxy

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestHostRulesMatchInOrder(t *testing.T) {
	rules := []HostRule{
		{Host: "ssh.example.", Match: ExactHost, Route: SSHRoute},
		{Host: "Example", Match: HostSuffix, Route: DirectRoute},
		{Host: "second.example", Match: ExactHost, Route: SSHRoute},
		{Host: "2001:db8::1", Match: ExactHost, Route: DirectRoute},
		{Host: "k.invalid", Match: ExactHost, Route: DirectRoute},
	}
	routes, err := CompileHostRules(rules)
	if err != nil {
		t.Fatal(err)
	}
	rules[1].Route = SSHRoute
	for target, want := range map[string]Route{
		"SSH.example:443":            SSHRoute,
		"second.example:80":          DirectRoute,
		"sub.Example.:443":           DirectRoute,
		"example:443":                DirectRoute,
		"bad..example:443":           SSHRoute,
		"K.invalid:443":              SSHRoute,
		"notexample:443":             SSHRoute,
		"second.example.invalid:443": SSHRoute,
		"[2001:0db8::1]:443":         DirectRoute,
		"other.invalid:443":          SSHRoute,
	} {
		if got := routes.selectRoute(target); got != want {
			t.Errorf("%s: route %v, want %v", target, got, want)
		}
	}
}

func TestHostRulesRejectInvalidRules(t *testing.T) {
	for _, rule := range []HostRule{
		{Match: ExactHost, Host: "", Route: DirectRoute},
		{Match: HostSuffix, Host: "*.example", Route: DirectRoute},
		{Match: HostSuffix, Host: "127.0.0.1", Route: DirectRoute},
		{Match: ExactHost, Host: "example:443", Route: DirectRoute},
		{Match: ExactHost, Host: "example", Route: 99},
		{Match: 99, Host: "example", Route: DirectRoute},
	} {
		if _, err := CompileHostRules([]HostRule{rule}); err == nil {
			t.Errorf("accepted invalid rule %+v", rule)
		}
	}
}

func TestCONNECTRoutesUseSOCKSOrDirectWithoutFallback(t *testing.T) {
	echoAddr, stopEcho := startTCPEchoServer(t)
	defer stopEcho()
	_, port, err := net.SplitHostPort(echoAddr)
	if err != nil {
		t.Fatal(err)
	}
	// Both names reach the same echo server if dialed directly.
	sshTarget := net.JoinHostPort("localhost", port)
	socks := startSOCKS5Server(t)
	t.Cleanup(socks.Close)
	dialer, err := NewSOCKS5Dialer(socks.Addr(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := CompileHostRules([]HostRule{
		{Host: "127.0.0.1", Match: ExactHost, Route: DirectRoute},
		{Host: "localhost", Match: HostSuffix, Route: SSHRoute},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := NewHTTPProxy(dialer, Options{Routes: routes})
	addr, err := p.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close(context.Background())
	connectViaAllProxy(t, "http://"+addr, echoAddr)
	if got := socks.ConnectCount(); got != 0 {
		t.Fatalf("direct route sent %d SOCKS requests", got)
	}
	connectViaAllProxy(t, "http://"+addr, sshTarget)
	if socks.ConnectCount() != 1 || socks.LastDest() != sshTarget {
		t.Fatalf("SOCKS route count=%d target=%q", socks.ConnectCount(), socks.LastDest())
	}
	socks.Close()
	checkCONNECTStatus(t, addr, sshTarget, http.StatusBadGateway)
	connectViaAllProxy(t, "http://"+addr, echoAddr)
}

func checkCONNECTStatus(t *testing.T, addr, target string, status int) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("CONNECT %s status %d, want %d", target, resp.StatusCode, status)
	}
}

func BenchmarkHostRuleSelection(b *testing.B) {
	rules := make([]HostRule, MaxHostRules)
	for i := range rules {
		rules[i] = HostRule{Host: fmt.Sprintf("entry%d.example", i), Match: HostSuffix, Route: DirectRoute}
	}
	routes, err := CompileHostRules(rules)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if routes.selectRoute("no-match.example:443") != SSHRoute {
			b.Fatal("unexpected direct route")
		}
	}
}
