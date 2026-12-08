package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
	"github.com/spf13/cobra"
)

// Adapted from the cxp stop test. The stop time is fixed and no service runs.
func TestTeamsStopAndStartAreIdempotentAndRecorded(t *testing.T) {
	dir := t.TempDir()
	anchor := filepath.Join(dir, "core.sqlite")
	disabled := store.DisabledPath(dir)
	rec := store.StopRecord{Source: store.StopByCLI, Host: "host-a", At: time.Unix(100, 0)}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	var out bytes.Buffer
	cmd.SetOut(&out)

	if err := startTeams(cmd, anchor); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "The Teams helper was not stopped; nothing to remove.\n" {
		t.Fatalf("start while not stopped:\n%s", got)
	}
	out.Reset()
	if err := stopTeams(cmd, anchor, rec); err != nil {
		t.Fatal(err)
	}
	want := "Stopping the Teams helper on all machines (created " + disabled + ").\n" +
		"No helper was running.\n" +
		"Helpers standing by and services on every machine stay idle and do not read Teams. Messages sent meanwhile are read when the helper starts again.\n" +
		"To start it again: pih teams start\n"
	if got := out.String(); got != want {
		t.Fatalf("stop:\n%s\nwant:\n%s", got, want)
	}
	recorded, ok, err := store.ReadStop(dir)
	if err != nil || !ok || recorded.Source != rec.Source || recorded.Host != rec.Host || !recorded.At.Equal(rec.At) {
		t.Fatalf("stop record %+v ok=%v err=%v", recorded, ok, err)
	}
	line := rec.Describe(disabled)
	out.Reset()
	if err := stopTeams(cmd, anchor, store.StopRecord{Source: store.StopByTeams, Host: "host-b", At: rec.At.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "Already stopped; nothing changed.\n"+line+"\n" {
		t.Fatalf("second stop:\n%s", got)
	}
	out.Reset()
	if err := startTeams(cmd, anchor); err != nil {
		t.Fatal(err)
	}
	was := strings.TrimSuffix(line, ". Start again with `pih teams start`.")
	want = "Started the Teams helper again on all machines (it was: " + was + "; removed " + disabled + ").\n"
	if got := out.String(); got != want {
		t.Fatalf("start:\n%s\nwant:\n%s", got, want)
	}
	if _, err := os.Stat(disabled); !os.IsNotExist(err) {
		t.Fatalf("the kill-switch file is still there: %v", err)
	}
}

func TestTeamsShutdownStopDescription(t *testing.T) {
	dir := t.TempDir()
	anchor := filepath.Join(dir, "core.sqlite")
	rec := store.StopRecord{Source: store.StopByTeams, Host: "host-a", At: time.Unix(100, 0)}
	if _, err := store.WriteStop(dir, rec); err != nil {
		t.Fatal(err)
	}
	got, err := teamsStopDescription(anchor)
	if err != nil || !strings.HasPrefix(got, "Stopped on all machines by `shutdown` in the Teams control chat (host-a, ") ||
		!strings.HasSuffix(got, "). Start again with `pih teams start`.") {
		t.Fatalf("shutdown description: %q, %v", got, err)
	}
}

func TestTeamsStoppedStatusAndServiceGuard(t *testing.T) {
	configureTeamsCLIForTest(t)
	cfg, err := configuredTeams()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(cfg.Anchor)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	disabled := store.DisabledPath(dir)
	if err := os.WriteFile(disabled, nil, 0600); err != nil {
		t.Fatal(err)
	}
	line := "Stopped on all machines: the kill-switch file " + disabled + " exists. Start again with `pih teams start`."
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := (&rootOptions{}).teamsStatus(cmd, nil); err != nil || out.String() != line+"\n" {
		t.Fatalf("status with hand-made stop = %q, %v", out.String(), err)
	}
	for _, action := range []string{"started", "restarted"} {
		err := errTeamsStoppedEverywhere(action)
		if want := line + "\nThe Teams service was not " + action + ": it would only stand by until then"; err == nil || err.Error() != want {
			t.Fatalf("service %s while stopped = %v, want %q", action, err, want)
		}
	}
	if _, err := store.RemoveStop(dir); err != nil {
		t.Fatal(err)
	}
	if err := errTeamsStoppedEverywhere("started"); err != nil {
		t.Fatalf("still reported stopped after start: %v", err)
	}
}
