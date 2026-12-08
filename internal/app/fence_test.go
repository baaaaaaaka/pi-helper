package app

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	corestore "github.com/baaaaaaaka/pi-helper/internal/core/store"
)

type closeTracker struct {
	io.Reader
	closed atomic.Bool
}

func (c *closeTracker) Close() error { c.closed.Store(true); return nil }

func TestTeamsFencedHTTPClientGatesWritesOnly(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var verdict error
	calls := atomic.Int32{}
	fence := func() error {
		calls.Add(1)
		return verdict
	}
	c := teamsFencedHTTPClient(srv.Client(), fence)
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Error(err)
		}
	})
	if calls.Load() != 0 || hits.Load() != 1 {
		t.Fatalf("GET: %d fence checks, %d requests; want 0 and 1", calls.Load(), hits.Load())
	}

	busy := errors.New("database is locked (5) (SQLITE_BUSY)")
	for _, refusal := range []error{corestore.ErrFenced, corestore.ErrNotAcquired, corestore.ErrDisabled, busy} {
		verdict = refusal
		body := &closeTracker{Reader: strings.NewReader("{}")}
		req, err := http.NewRequest(http.MethodPost, srv.URL, body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Do(req); !errors.Is(err, refusal) {
			t.Fatalf("POST with fence %v: error %v", refusal, err)
		}
		if !body.closed.Load() {
			t.Fatalf("POST with fence %v: request body not closed", refusal)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("a refused write reached the server (%d requests)", hits.Load())
	}
}
