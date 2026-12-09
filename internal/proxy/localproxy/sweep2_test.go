package localproxy

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestConnectForwardsBufferedFirstPacket(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "received "+r.URL.Path)
	}))
	defer origin.Close()
	target := strings.TrimPrefix(origin.URL, "http://")
	server := startSweepProxy(t)
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tcp := conn.(*net.TCPConn)
	fmt.Fprintf(tcp, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\nGET /first HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", target, target, target)
	reader := bufio.NewReader(tcp)
	reply, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil || reply.StatusCode != 200 {
		t.Fatalf("CONNECT response: %v, %v", reply, err)
	}
	if err := tcp.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	reply, err = http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Body.Close()
	body, err := io.ReadAll(reply.Body)
	if err != nil || string(body) != "received /first" {
		t.Fatalf("tunnel body = %q, %v", body, err)
	}
}

func TestTruncatedChunkedResponseFails(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		io.WriteString(conn, "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n4\r\npart\r\n")
	}))
	defer origin.Close()
	proxy := startSweepProxy(t)
	route, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(route)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	reply, err := client.Get(origin.URL)
	if err != nil {
		return
	}
	defer reply.Body.Close()
	if body, err := io.ReadAll(reply.Body); err == nil {
		t.Fatalf("truncated response completed: status %d, body %q", reply.StatusCode, body)
	}
}

func startSweepProxy(t *testing.T) *httptest.Server {
	t.Helper()
	p := NewHTTPProxy(dialerFunc(net.Dial), Options{})
	server := httptest.NewServer(http.HandlerFunc(p.serveHTTP))
	t.Cleanup(server.Close)
	return server
}
