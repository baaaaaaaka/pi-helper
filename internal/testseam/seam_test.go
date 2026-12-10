package testseam

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTeamsTestSeamIsOffUnlessSet(t *testing.T) {
	for _, set := range []bool{false, true} {
		s, err := Load(func(key string) (string, bool) {
			if key != Env {
				t.Fatal(key)
			}
			return "", set
		})
		if s != nil || set != errors.Is(err, ErrInvalid) {
			t.Fatalf("set=%v: seam %v, err %v", set, s, err)
		}
	}
}

func TestTeamsTestSeamRejectsAnythingButALoopbackEndpoint(t *testing.T) {
	for _, raw := range []string{
		"", "instance=x", "endpoint=https://127.0.0.1:1234",
		"endpoint=http://graph.microsoft.com:80", "endpoint=http://10.0.0.1:8080",
		"endpoint=http://127.0.0.1", "endpoint=http://127.0.0.1:0", "endpoint=http://127.0.0.1:65536",
		"endpoint=http://127.0.0.1:1234/v1.0", "endpoint=http://u:p@127.0.0.1:1234",
		"endpoint=http://127.0.0.1:1234?", "endpoint=http://127.0.0.1:1234#",
		"endpoint=http://127.0.0.1:1234;bogus=1",
		"endpoint=http://127.0.0.1:1234;timing=slow",
		"endpoint=http://127.0.0.1:1234;clock=wall",
		"endpoint=http://127.0.0.1:1234;timing.Tick=1s",
		"endpoint=http://127.0.0.1:1234;timing.SilenceHint=-1s",
		"endpoint=http://127.0.0.1:1234;hostname",
		"endpoint=http://127.0.0.1:1234;hostname=../unsafe",
		"endpoint=http://127.0.0.1:1234;instance=a\x01b",
		"endpoint=http://127.0.0.1:1234;cpuprofile=relative/dir",
		"endpoint=http://127.0.0.1:1234;instance=a;instance=b",
	} {
		if _, err := Parse(raw); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: err = %v, want ErrInvalid", raw, err)
		}
	}
}

func TestTeamsTestSeamTimingProfiles(t *testing.T) {
	s, err := Parse("endpoint=http://127.0.0.1:1234")
	if err != nil || s.FastInterval() != 0 || s.AccountReadRate() != 0 {
		t.Fatalf("default timing = %+v, %v", s, err)
	}
	s, err = Parse("endpoint=http://[::1]:1234; timing=fast:250ms; timing.SilenceHint=3s; timing.SilenceRepeat=5s; timing.SilenceCancelHint=7s; timing.RefusalRecheck=500ms;hostname=host-b")
	if err != nil {
		t.Fatal(err)
	}
	if s.Hostname() != "host-b" || s.FastInterval() != 250*time.Millisecond || s.AccountReadRate() != 16 {
		t.Fatalf("fast timing or host = %+v", s)
	}
	for name, want := range map[string]time.Duration{
		"SilenceHint": 3 * time.Second, "SilenceRepeat": 5 * time.Second,
		"SilenceCancelHint": 7 * time.Second, "RefusalRecheck": 500 * time.Millisecond,
	} {
		if got := s.Override(name); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

func TestSilenceClockReadsOnlyTheScenarioTime(t *testing.T) {
	home := t.TempDir()
	seam, err := Parse("endpoint=http://127.0.0.1:1234;clock=silence")
	if err != nil {
		t.Fatal(err)
	}
	if clock, delivered := (*Seam)(nil).SilenceClock(home); clock != nil || delivered != nil {
		t.Fatal("unset seam enabled the clock")
	}
	clock, delivered := seam.SilenceClock(home)
	ready := filepath.Join(home, SilenceInputFile)
	if _, err := os.Stat(ready); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("delivery already signaled: %v", err)
	}
	if err := delivered(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ready); err != nil {
		t.Fatal(err)
	}
	if _, err := clock(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing clock file: %v", err)
	}
	path := filepath.Join(home, SilenceClockFile)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{time.Unix(100, 0), time.Unix(102, 0)} {
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		if got, err := clock(); err != nil || !got.Equal(at) {
			t.Fatalf("clock = %v, %v; want %v", got, err, at)
		}
	}
}

func TestTeamsTestSeamSendsEveryRequestToTheEndpointUnchanged(t *testing.T) {
	type seen struct{ method, uri, host, scheme, instance, auth, body string }
	got := make(chan seen, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		got <- seen{r.Method, r.RequestURI, r.Header.Get(HeaderOriginalHost), r.Header.Get(HeaderOriginalScheme),
			r.Header.Get(HeaderInstance), r.Header.Get("Authorization"), string(b)}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	s, err := Parse("endpoint=" + srv.URL + ";instance=pih-7")
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://graph.microsoft.com/v1.0/chats/19:a@thread.v2/messages?$top=5", strings.NewReader(`{"x":1}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer t")
	resp, err := s.Client(srv.Client()).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	want := seen{"POST", "/v1.0/chats/19:a@thread.v2/messages?$top=5", "graph.microsoft.com", "https", "pih-7", "Bearer t", `{"x":1}`}
	if g := <-got; g != want {
		t.Fatalf("endpoint saw %+v, want %+v", g, want)
	}
	if req.Header.Get(HeaderInstance) != "" || req.URL.Host != "graph.microsoft.com" {
		t.Fatalf("original request mutated: %v", req)
	}
}
