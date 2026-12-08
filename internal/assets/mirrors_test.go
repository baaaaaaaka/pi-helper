package assets

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
)

const fixtureCorrupt = -1

func TestDownloadFallsBackToMirrors(t *testing.T) {
	const data = "fixed release"
	for _, c := range []struct {
		name                  string
		primary, mirror       int
		primaryHit, mirrorHit int32
		kind                  Kind
		permanent             bool
	}{
		{"primary serves", 200, 200, 1, 0, "", false},
		{"primary missing (404)", 404, 200, 1, 1, "", false},
		{"primary serves wrong bytes", fixtureCorrupt, 200, 1, 1, "", false},
		{"primary down (503)", 503, 200, 1, 1, "", false},
		{"missing everywhere is permanent", 404, 404, 1, 1, Network, true},
		{"a mirror that is only down keeps the error retryable", 404, 503, 1, 3, Network, false},
		{"wrong bytes everywhere is an integrity error", fixtureCorrupt, fixtureCorrupt, 1, 1, Checksum, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			primary, p := mirrorFixture(t, c.primary, data)
			mirror, m := mirrorFixture(t, c.mirror, data)
			a := downloadAsset(primary.URL, []byte(data))
			a.Mirrors = []string{mirror.URL}
			in := New(t.TempDir(), primary.Client())
			ref, err := in.Acquire(t.Context(), a)
			if KindOf(err) != c.kind || errors.Is(err, errPermanent) != c.permanent {
				t.Fatalf("unexpected result: %v", err)
			}
			if ref != nil {
				defer ref.Close()
				got, err := os.ReadFile(ref.Path)
				if err != nil || string(got) != data {
					t.Fatalf("downloaded bytes differ from the pin: %q, %v", got, err)
				}
			}
			if p.Load() != c.primaryHit || m.Load() != c.mirrorHit {
				t.Fatalf("hits: primary %d (want %d), mirror %d (want %d)", p.Load(), c.primaryHit, m.Load(), c.mirrorHit)
			}
		})
	}
}

func mirrorFixture(t *testing.T, status int, data string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch status {
		case 200:
			fmt.Fprint(w, data)
		case fixtureCorrupt:
			fmt.Fprint(w, "X"+data[1:])
		default:
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(s.Close)
	return s, &hits
}
