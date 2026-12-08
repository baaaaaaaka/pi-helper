package cli

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/spf13/cobra"
)

func TestHistoryTUIRequiresTerminal(t *testing.T) {
	for _, args := range [][]string{nil, {"tui"}, {"history", "tui"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var output bytes.Buffer
			got := Execute(t.Context(), args, strings.NewReader(""), &output, &output)
			if got != 1 || !strings.Contains(output.String(), "History TUI requires an interactive terminal") {
				t.Fatalf("exit %d, output %q", got, output.String())
			}
		})
	}
}

func TestHistoryTUIAttachError(t *testing.T) {
	busy := errors.New("session is open on another host")
	for _, tc := range []struct {
		err  error
		hint bool
	}{
		{&os.PathError{Op: "open", Path: "/run/attach.token", Err: os.ErrNotExist}, true},
		{&net.OpError{Op: "dial", Net: "unix", Err: syscall.ECONNREFUSED}, true},
		{os.ErrPermission, false},
		{busy, false},
	} {
		got := historyAttachError(tc.err)
		if !errors.Is(got, tc.err) || strings.Contains(got.Error(), "pih daemon run") != tc.hint {
			t.Errorf("historyAttachError(%v) = %v, want daemon hint %t", tc.err, got, tc.hint)
		}
	}
}

func TestHistoryTUISetupSkipsConfiguredPi(t *testing.T) {
	agent := t.TempDir()
	path := filepath.Join(agent, "settings.json")
	direct := false
	cfg := config.Config{ProxyEnabled: &direct}
	o := rootOptions{}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetIn(strings.NewReader(""))
	if _, err := o.setupBeforeHistory(cmd, cfg, agent, ""); err == nil {
		t.Fatal("missing Pi defaults should require interactive setup")
	}
	if err := os.WriteFile(path, []byte(`{"defaultProvider":"fake","defaultModel":"probe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := o.setupBeforeHistory(cmd, cfg, agent, ""); err != nil {
		t.Fatalf("configured Pi tried to start interactive setup: %v", err)
	}
	if _, err := o.setupBeforeHistory(cmd, config.Config{}, agent, ""); err == nil {
		t.Fatal("missing proxy preference should require interactive setup")
	}
}
