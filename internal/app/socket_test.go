package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

type testEndpointLease struct {
	endpoint attach.Endpoint
	released chan struct{}
}

func (l testEndpointLease) Endpoint() attach.Endpoint { return l.endpoint }
func (l testEndpointLease) Release()                  { close(l.released) }

func TestAttachSocketAuthenticatesAndHoldsEndpoint(t *testing.T) {
	root, err := os.MkdirTemp("", "pa-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testOK(t, os.RemoveAll(root)) })
	ctx, cancel := context.WithCancel(t.Context())
	held := testEndpointLease{attach.Endpoint{Path: "/test/host.sock", Token: "host-capability"}, make(chan struct{})}
	calls := make(chan string, 1)
	resolve := func(_ context.Context, s string) (endpointLease, error) {
		calls <- s
		return held, nil
	}
	broker, err := listenAttach(root, resolve, &diagnostics{out: io.Discard, now: time.Now})
	testOK(t, err)
	if second, err := listenAttach(root, resolve, broker.log); err == nil {
		testOK(t, second.close())
		t.Fatal("duplicate daemon acquired the runtime directory")
	}
	done := make(chan error, 1)
	go func() { done <- broker.run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		testOK(t, broker.close())
	})
	try := func() {
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(root, socketName))
		testOK(t, err)
		testOK(t, json.NewEncoder(conn).Encode(attachRequest{Token: "bad capability", Session: "forged"}))
		var reply attachReply
		if err := readAttach(conn, &reply); !errors.Is(err, io.EOF) {
			t.Fatalf("invalid token returned %+v, %v", reply, err)
		}
		testOK(t, conn.Close())
	}
	try()
	deadline, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	got, conn, err := requestAttach(deadline, root, "session")
	testOK(t, err)
	if got != held.endpoint || <-calls != "session" {
		t.Fatalf("unexpected endpoint %+v", got)
	}
	select {
	case <-held.released:
		t.Fatal("endpoint lease released before detach")
	default:
	}
	testOK(t, conn.Close())
	select {
	case <-held.released:
	case <-deadline.Done():
		t.Fatal("detach did not release endpoint")
	}
}

func testOK(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestTerminalRejectsHostThatSwitchedSessions(t *testing.T) {
	dir, err := os.MkdirTemp("", "pih-")
	testOK(t, err)
	t.Cleanup(func() { testOK(t, os.RemoveAll(dir)) })
	path := filepath.Join(dir, "s")
	want := session.SessionID{Path: filepath.Join(dir, "a.jsonl"), HeaderID: "a"}
	const token = "secret"
	listener := listenTestHost(t, path, token)
	other := session.SessionID{Path: filepath.Join(dir, "b.jsonl"), HeaderID: "b"}
	host := &managedHost{id: other, endpoint: piagent.Endpoint{Socket: path, Token: token}}
	issuedAttach := make(chan bool, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			issuedAttach <- false
			return
		}
		defer conn.Close()
		issuedAttach <- serveSwitchedHost(conn, other.Path)
	}()
	ref := &hostLease{host: host, target: want}
	link, err := attach.Open(t.Context(), ref.Endpoint(), attach.Size{Columns: 80, Rows: 24})
	if link != nil {
		link.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "Pi host changed sessions before terminal attach") {
		t.Fatalf("expected session mismatch after hello: %v", err)
	}
	if <-issuedAttach {
		t.Fatal("sent attach to host for session b")
	}
}

func listenTestHost(t *testing.T, path, token string) net.Listener {
	t.Helper()
	network, address := "unix", path
	if runtime.GOOS == "windows" {
		network, address = "tcp4", "127.0.0.1:0"
	}
	listener, err := net.Listen(network, address)
	testOK(t, err)
	t.Cleanup(func() { testOK(t, listener.Close()) })
	if network == "tcp4" {
		port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
		mac := hmac.New(sha256.New, []byte(token))
		_, _ = io.WriteString(mac, port)
		testOK(t, os.WriteFile(path, []byte(port+"\n"+hex.EncodeToString(mac.Sum(nil))), 0600))
	}
	return listener
}

func serveSwitchedHost(conn net.Conn, changedPath string) bool {
	first, err := hostframe.Read[map[string]string](conn)
	if err != nil {
		return false
	}
	reply := map[string]any{"type": "response", "id": first["id"],
		"result": map[string]any{"target": map[string]string{"path": changedPath, "id": "b"}}}
	if err := hostframe.Write(conn, reply); err != nil {
		return false
	}
	next, err := hostframe.Read[struct{ ID, Type string }](conn)
	if err != nil {
		return false
	}
	_ = hostframe.Write(conn, map[string]string{"type": "response", "id": next.ID})
	return next.Type == "attach"
}

func TestBrokerHoldsPiAdmissionsUntilUpgradeClientCloses(t *testing.T) {
	dir, err := os.MkdirTemp("", "pih-gate-")
	testOK(t, err)
	t.Cleanup(func() { testOK(t, os.RemoveAll(dir)) })
	log := &diagnostics{out: io.Discard, now: func() time.Time { return time.Unix(1, 0) }}
	b, err := listenAttach(dir, nil, log)
	testOK(t, err)
	defer b.close()
	pool := &hostPool{}
	resumed := make(chan struct{})
	b.drainPi = func(ctx context.Context) (func(), error) {
		resume, err := pool.drainPi(ctx)
		if err != nil {
			return nil, err
		}
		return func() { resume(); close(resumed) }, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- b.run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()
	resume, err := (PiUpgradeGate{RuntimeDir: dir}).Drain(ctx)
	testOK(t, err)
	if pool.admissions.begin() {
		pool.admissions.end()
		t.Fatal("new Pi work admitted during upgrade")
	}
	resume()
	<-resumed
	if !pool.admissions.begin() {
		t.Fatal("Pi work was not resumed after the upgrader disconnected")
	}
	pool.admissions.end()
}

func TestPiAdmissionsWaitForExistingWork(t *testing.T) {
	var admissions piAdmissions
	if !admissions.begin() {
		t.Fatal("initial work was blocked")
	}
	drained, resume, err := admissions.pause()
	testOK(t, err)
	defer resume()
	select {
	case <-drained:
		t.Fatal("drain completed while existing work held a reference")
	default:
	}
	if admissions.begin() {
		t.Fatal("new work admitted while draining")
	}
	admissions.end()
	<-drained
}
