package fakegraph_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

func TestRevokeAndRefreshThroughTheSeam(t *testing.T) {
	g := fakegraph.New(fakegraph.Options{})
	t.Cleanup(g.Close)
	seam, err := testseam.Parse("endpoint=" + g.URL() + ";instance=pih-owner")
	if err != nil {
		t.Fatal(err)
	}
	client := seam.Client(&http.Client{})
	access, refresh := g.IssueTokens("owner")
	g.RevokeAccessToken(access)
	if status := graphMe(t, client, access); status != http.StatusUnauthorized {
		t.Fatal(status)
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "scope": {"Chat.ReadWrite"}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		"https://login.microsoftonline.com/"+fakegraph.TenantID+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var tokens struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tokens); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh: HTTP %d: %v", resp.StatusCode, err)
	}
	if tokens.Access == access || tokens.Refresh == refresh || tokens.Refresh == "" {
		t.Fatalf("token pair was not renewed: %+v", tokens)
	}
	if status := graphMe(t, client, tokens.Access); status != http.StatusOK {
		t.Fatal(status)
	}
	got := g.Requests(fakegraph.RequestFilter{Instance: "pih-owner"})
	if len(got) != 3 || got[1].Host != "login.microsoftonline.com" {
		t.Fatalf("request log: %+v", got)
	}
}

func graphMe(t *testing.T, c *http.Client, token string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://graph.microsoft.com/v1.0/me", nil)
	req.RequestURI = ""
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.Do(req.WithContext(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}
