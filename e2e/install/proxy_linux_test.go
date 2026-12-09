package installtest

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
)

const (
	fixtureTimeout = 30 * time.Second
	maxTunnels     = 64
)

func startConnectProxy(t *testing.T, handler http.Handler) (addr, ca string) {
	t.Helper()
	cert, ca := proxyCertificate(t)
	listener := &pipeListener{connections: make(chan net.Conn), done: make(chan struct{})}
	server := httptest.NewUnstartedServer(handler)
	must(t, server.Listener.Close())
	server.Listener = listener
	server.Config.ReadHeaderTimeout = fixtureTimeout
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	t.Cleanup(server.Close)

	proxy := localproxy.NewHTTPProxy(listener, localproxy.Options{})
	addr, err := proxy.Start("127.0.0.1:0")
	must(t, err)
	t.Cleanup(func() {
		server.CloseClientConnections()
		ctx, cancel := context.WithTimeout(context.Background(), fixtureTimeout)
		defer cancel()
		if err := proxy.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return addr, ca
}

func proxyCertificate(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"nodejs.org", "pi.dev", "graph.microsoft.com"},
		NotBefore: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:  time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC),
		IsCA:      true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	must(t, err)
	path := filepath.Join(t.TempDir(), "ca.pem")
	must(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, path
}

type pipeListener struct {
	connections chan net.Conn
	closeOnce   sync.Once
	done        chan struct{}
}

type pipeAddress string

func (a pipeAddress) Network() string { return "pipe" }
func (a pipeAddress) String() string  { return string(a) }

func (p *pipeListener) Addr() net.Addr { return pipeAddress("fixture") }
func (p *pipeListener) Close() error {
	p.closeOnce.Do(func() { close(p.done) })
	return nil
}

func (p *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-p.connections:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}

func (p *pipeListener) Dial(_ string, address string) (net.Conn, error) {
	if address != "nodejs.org:443" && address != "pi.dev:443" && address != "graph.microsoft.com:443" {
		return nil, fmt.Errorf("unexpected CONNECT target %s", address)
	}
	client, server := net.Pipe()
	select {
	case p.connections <- server:
		return client, nil
	case <-p.done:
		return nil, errors.Join(net.ErrClosed, client.Close(), server.Close())
	}
}

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "ssh" {
		if err := runSSH(os.Args[1:], os.Getenv("INSTALL_TEST_CONNECT")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if os.Getenv("INSTALL_TEST_SSH_EXIT_255") == "1" && !slices.Contains(os.Args, "-G") {
			os.Exit(255)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runSSH(args []string, proxy string) error {
	if slices.Contains(args, "-G") {
		return nil
	}
	dynamic := slices.Index(args, "-D")
	if dynamic < 0 || dynamic+1 == len(args) {
		return errors.New("fixture ssh expected -D")
	}
	listener, err := net.Listen("tcp", args[dynamic+1])
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cancelAccept := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer cancelAccept()
	for range maxTunnels {
		c, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) && ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		go func() {
			if err := forwardSOCKS(c, proxy); err != nil && !errors.Is(err, io.EOF) {
				fmt.Fprintln(os.Stderr, "fixture ssh:", err)
			}
		}()
	}
	return errors.New("fixture ssh reached connection limit")
}

func forwardSOCKS(c net.Conn, proxy string) error {
	defer c.Close()
	mustRead := func(p []byte) error { _, err := io.ReadFull(c, p); return err }
	if err := c.SetDeadline(time.Now().Add(fixtureTimeout)); err != nil {
		return err
	}
	var greeting [3]byte
	if err := mustRead(greeting[:]); err != nil {
		return err
	}
	if greeting != [3]byte{5, 1, 0} {
		return fmt.Errorf("unexpected SOCKS greeting %x", greeting)
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return err
	}
	var request [5]byte
	if err := mustRead(request[:]); err != nil {
		return err
	}
	if request[0] != 5 || request[1] != 1 || request[3] != 3 {
		return fmt.Errorf("unexpected SOCKS request %x", request)
	}
	namePort := make([]byte, int(request[4])+2)
	if err := mustRead(namePort); err != nil {
		return err
	}
	host := string(namePort[:len(namePort)-2])
	port := binary.BigEndian.Uint16(namePort[len(namePort)-2:])
	return forwardConnect(c, proxy, net.JoinHostPort(host, strconv.Itoa(int(port))))
}

func forwardConnect(c net.Conn, proxy, target string) error {
	upstream, err := net.DialTimeout("tcp", proxy, fixtureTimeout)
	if err != nil {
		return err
	}
	defer upstream.Close()
	if err := upstream.SetDeadline(time.Now().Add(fixtureTimeout)); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(upstream, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		return err
	}
	body := bufio.NewReader(upstream)
	resp, err := http.ReadResponse(body, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("CONNECT %s: %s", target, resp.Status)
	}
	if _, err := c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(upstream, c)
		done <- errors.Join(err, upstream.(*net.TCPConn).CloseWrite())
	}()
	_, err = io.Copy(c, body)
	return errors.Join(err, c.Close(), <-done)
}
