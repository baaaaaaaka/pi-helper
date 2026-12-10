package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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

func TestDaemonUpdateCannotReplaceNewerActivation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("release fixture self-tests with a POSIX script")
	}
	dir := t.TempDir()
	o := rootOptions{configPath: filepath.Join(dir, "config.sqlite")}
	store, err := o.runtimeStore()
	if err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(dir, "newer")
	const payload = "#!/bin/sh\ntest \"$1\" = selftest\n"
	writePiLaunchFixture(t, current, payload, 0o700)
	archive := filepath.Join(dir, "bundle")
	writeInstallerBundle(t, archive)
	bundle, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	published := time.Unix(100, 0).UTC()
	u := daemonFixtureUpdater(t, o, payload, bundle, published, func() {
		if _, err := store.Install(t.Context(), current, "1.2.5", verifyRuntimeConfig(o.configPath)); err != nil {
			t.Fatal(err)
		}
	})
	offer, err := u.Check(t.Context(), false, true)
	if err != nil || offer.Tag != "v1.2.4" {
		t.Fatalf("update offer = %+v, %v", offer, err)
	}
	if err := u.Install(t.Context(), offer); !errors.Is(err, self.ErrStale) {
		t.Fatalf("stale background update: %v", err)
	}
	got, err := store.Current(t.Context())
	if err != nil || got.Version != "v1.2.5" {
		t.Fatalf("active runtime = %+v, %v", got, err)
	}
}

func daemonFixtureUpdater(t *testing.T, o rootOptions, payload string, bundle []byte, at time.Time, activate func()) daemonUpdater {
	t.Helper()
	asset := fmt.Sprintf("pih_1.2.4_%s_%s", runtime.GOOS, runtime.GOARCH)
	const bundleName = "pih_runtime_1.2.4.tar.gz"
	releases := "[" + updateTestRelease("1.2.4", at, false) + "]"
	source := self.ReleaseSource{Repo: "owner/project", Client: &http.Client{Transport: updateTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch filepath.Base(req.URL.Path) {
		case "update-index.json":
			body = `{"version":1,"repo":"owner/project","releases":` + releases + "}"
		case "releases":
			body = releases
		case "checksums.txt":
			body = fmt.Sprintf("%x  %s\n%x  %s\n", sha256.Sum256([]byte(payload)), asset, sha256.Sum256(bundle), bundleName)
		case asset:
			activate()
			body = payload
		case bundleName:
			body = string(bundle)
		default:
			t.Fatalf("unexpected release request %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	return o.releaseUpdater(source, "1.2.3", func() time.Time { return at.Add(time.Hour) })
}

// A shared office address exhausts GitHub's unauthenticated API limit; helper
// update prerelease must still install from the static release index.
func TestDaemonUpdaterInstallsFromIndexWhenTheAPIIsRateLimited(t *testing.T) {
	published := time.Unix(100, 0).UTC()
	var installed string
	u := daemonUpdater{
		source: self.ReleaseSource{Repo: "owner/project", Client: &http.Client{Transport: updateTestTransport(
			func(req *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(req.URL.Path, "update-index.json") {
					body := `{"message":"API rate limit exceeded"}`
					return &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Body: io.NopCloser(strings.NewReader(body))}, nil
				}
				body := `{"version":1,"repo":"owner/project","releases":[` + updateTestRelease("1.2.5-rc.2", published, true) + "]}"
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}},
		installed: "1.2.3",
		now:       func() time.Time { return published.Add(time.Hour) },
		install: func(_ context.Context, candidate self.AutoUpdateCandidate) error {
			installed = candidate.TagName
			return nil
		},
	}
	offer, err := u.Check(t.Context(), true, true)
	if err != nil || offer.Tag != "v1.2.5-rc.2" {
		t.Fatalf("offer %+v, error %v", offer, err)
	}
	if err := u.Install(t.Context(), offer); err != nil || installed != "v1.2.5-rc.2" {
		t.Fatalf("installed %q, error %v", installed, err)
	}
}
