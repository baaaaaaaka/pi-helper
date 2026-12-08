package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
)

type testEndpointLease struct {
	endpoint attach.Endpoint
	released chan struct{}
}

func (l testEndpointLease) Endpoint() attach.Endpoint { return l.endpoint }
func (l testEndpointLease) Release()                  { close(l.released) }

func TestAttachSocketAuthenticatesAndHoldsEndpoint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix attach")
	}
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
