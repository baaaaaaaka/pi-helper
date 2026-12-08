package catalog

import "testing"

// From cxp internal/core/engine/teams_run_status_test.go:93.
func TestTextReconnectingMatchesV0120(t *testing.T) {
	catalog := testCatalog(t)
	for _, c := range []struct{ message, code, want string }{
		{"", "", "Connection dropped. Pi is reconnecting.\n\nReconnecting..."},
		{"Connection dropped. Pi is reconnecting.", "", "Connection dropped. Pi is reconnecting."},
		{" Reconnecting... 1/5 ", " responseStreamDisconnected ", "Connection dropped. Pi is reconnecting.\n\nReconnecting... 1/5\nReason: responseStreamDisconnected"},
	} {
		if got := catalog.Reconnecting(c.message, c.code).Markdown; got != c.want {
			t.Errorf("textReconnecting(%q, %q) = %q, want %q", c.message, c.code, got, c.want)
		}
	}
}
