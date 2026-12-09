package localproxy

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPForwardingRemovesProxyCredentials(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("Authorization") != "test-origin" {
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer origin.Close()
	proxy := NewHTTPProxy(dialerFunc(net.Dial), Options{})
	req := httptest.NewRequest(http.MethodGet, origin.URL, nil)
	req.Header.Set("Proxy-Authorization", "test-proxy")
	req.Header.Set("Authorization", "test-origin")
	resp := httptest.NewRecorder()
	proxy.serveHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("origin rejected forwarded headers: status %d", resp.Code)
	}
}

func TestCONNECTPreservesResponseAfterClientCloseWrite(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	served := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			served <- err
			return
		}
		defer conn.Close()
		input, err := io.ReadAll(conn)
		if err == nil && string(input) != "request" {
			err = fmt.Errorf("upstream read %q", input)
		}
		if err == nil {
			_, err = io.WriteString(conn, "response")
		}
		served <- err
	}()
	handler := NewHTTPProxy(dialerFunc(net.Dial), Options{})
	proxy := httptest.NewServer(http.HandlerFunc(handler.serveHTTP))
	defer proxy.Close()
	conn, err := net.DialTCP("tcp4", nil, proxy.Listener.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", ln.Addr(), ln.Addr()); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT: %v, %v", res, err)
	}
	if _, err := io.WriteString(conn, "request"); err != nil {
		t.Fatal(err)
	}
	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(reader)
	if err != nil || string(body) != "response" {
		t.Fatalf("read response: %q, %v", body, err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
