package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

func TestTeamsForcedDeviceLoginUsesGraphSeam(t *testing.T) {
	requests := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		select {
		case requests <- req.Method + " " + req.Header.Get(testseam.HeaderOriginalHost) + req.URL.Path:
		default:
			t.Error("unexpected second device request")
		}
		w.WriteHeader(http.StatusBadRequest)
		if _, err := io.WriteString(w, `{"error":"fake_device_code"}`); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	t.Setenv(testseam.Env, "endpoint="+srv.URL+";instance=cli")
	cmd := (&rootOptions{}).teamsLogin("read", func(string) (chteams.AuthConfig, error) {
		return chteams.AuthConfig{TenantID: "test-tenant", ClientID: "test-client", Scopes: chteams.DefaultReadScopes}, nil
	})
	cmd.SetArgs([]string{"--force"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.ExecuteContext(t.Context())
	if err == nil || !strings.Contains(err.Error(), "fake_device_code") {
		t.Fatalf("device login error = %v", err)
	}
	select {
	case got := <-requests:
		if want := "POST login.microsoftonline.com/test-tenant/oauth2/v2.0/devicecode"; got != want {
			t.Errorf("device request = %q, want %q", got, want)
		}
	default:
		t.Fatal("device request did not reach the fake endpoint")
	}
}

func TestTeamsInvalidGraphSeamFailsBeforeHTTP(t *testing.T) {
	t.Setenv(testseam.Env, "endpoint=https://graph.microsoft.com")
	err := (&rootOptions{}).withTeamsHTTP(t.Context(), func(*http.Client) error {
		t.Fatal("invalid seam reached Graph client")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), testseam.Env) {
		t.Fatalf("Graph seam error = %v", err)
	}
}
