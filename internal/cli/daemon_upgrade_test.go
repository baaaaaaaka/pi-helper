package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/update/self"

	"github.com/spf13/cobra"
)

func TestDaemonConfigProvidesHelperUpdater(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PIH_HOST_ENTRY", t.TempDir())
	cmd := &cobra.Command{}
	cmd.SetErr(io.Discard)
	cfg, err := (&rootOptions{}).daemonConfig(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Updater == nil {
		t.Fatal("production daemon did not configure the helper updater")
	}
}

type updateTestTransport func(*http.Request) (*http.Response, error)

func (f updateTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDaemonUpdaterSelectsAndInstallsRequestedChannel(t *testing.T) {
	const stable, prerelease = "1.2.4", "1.2.5-rc.2"
	published := time.Unix(100, 0).UTC()
	var installed string
	u := daemonUpdater{
		source: self.ReleaseSource{Repo: "owner/project", Client: &http.Client{Transport: updateTestTransport(
			func(req *http.Request) (*http.Response, error) {
				final := updateTestRelease(stable, published, false)
				rc := updateTestRelease(prerelease, published, true)
				body := "[" + final + "," + rc + "]"
				if strings.HasSuffix(req.URL.Path, "update-index.json") {
					body = `{"version":1,"repo":"owner/project","releases":` + body + "}"
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}},
		installed: "1.2.3",
		now:       func() time.Time { return published.Add(time.Hour) },
		install: func(_ context.Context, candidate self.AutoUpdateCandidate) error {
			installed = candidate.TagName
			return nil
		},
	}
	for _, channel := range [...]struct {
		prerelease bool
		want       string
	}{{false, "v" + stable}, {true, "v" + prerelease}} {
		offer, err := u.Check(t.Context(), channel.prerelease, true)
		if err != nil || offer.Tag != channel.want {
			t.Fatalf("manual update offer %+v, error %v, want %q", offer, err, channel.want)
		}
		if err := u.Install(t.Context(), offer); err != nil || installed != channel.want {
			t.Fatalf("installed %q, error %v, want %q", installed, err, channel.want)
		}
	}
}

func updateTestRelease(version string, published time.Time, prerelease bool) string {
	asset := fmt.Sprintf("pih_%s_%s_%s", version, runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		asset += ".exe"
	}
	return fmt.Sprintf(`{"tag_name":%q,"published_at":%q,"prerelease":%t,"assets":[{"name":%q}]}`,
		"v"+version, published.Format(time.RFC3339), prerelease, asset)
}
