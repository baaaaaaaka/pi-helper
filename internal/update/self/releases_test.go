package self

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func releaseResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestListReleasesPaginates(t *testing.T) {
	calls := 0
	source := ReleaseSource{Repo: "owner/name", Client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/repos/owner/name/releases" || r.Header.Get("User-Agent") != "pih" {
			t.Fatalf("unexpected request %s", r.URL)
		}
		switch r.URL.Query().Get("page") {
		case "1":
			resp := releaseResponse("[{\"tag_name\":\"v1.2.4\"}]")
			resp.Header.Set("Link", "<https://api.github.com/repos/owner/name/releases?page=2>; rel=\"next\"")
			return resp, nil
		case "2":
			return releaseResponse("[{\"tag_name\":\"v1.2.5\"}]"), nil
		default:
			t.Fatalf("unexpected page %s", r.URL)
			return nil, nil
		}
	})}}
	releases, err := source.List(t.Context())
	if err != nil || calls != 2 || len(releases) != 2 {
		t.Fatalf("calls=%d releases=%+v err=%v", calls, releases, err)
	}
}

func TestFetchReleaseIndexValidatesRepoAndPreservesAsset(t *testing.T) {
	source := ReleaseSource{Repo: "owner/name", Client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/owner/name/auto-update-index/update-index.json" {
			t.Fatalf("unexpected index URL %s", r.URL)
		}
		return releaseResponse("{\"version\":1,\"repo\":\"owner/name\",\"releases\":[{\"tag_name\":\"v1.2.4\",\"priority\":\"p0\",\"assets\":[{\"name\":\"pih_1.2.4_linux_amd64\"}]}]}"), nil
	})}}
	releases, err := source.Index(t.Context(), "")
	if err != nil || len(releases) != 1 || releases[0].TagName != "v1.2.4" || releases[0].Priority != "p0" || !releaseHasAsset(releases[0], "pih_1.2.4_linux_amd64") {
		t.Fatalf("index = %+v err=%v", releases, err)
	}
	source.Repo = "other/repo"
	if _, err := source.Index(t.Context(), "https://index.invalid/owner/name/auto-update-index/update-index.json"); err == nil {
		t.Fatal("accepted index for a different repository")
	}
}

func TestDownloadChecksums(t *testing.T) {
	const asset = "pih_1.2.4_linux_amd64"
	candidate := AutoUpdateCandidate{TagName: "v1.2.4", Asset: asset}
	for _, test := range []struct {
		name, checksum string
		wantErr        bool
	}{
		{"match", fmt.Sprintf("%x", sha256.Sum256([]byte("binary"))), false},
		{"mismatch", strings.Repeat("a", 64), true},
		{"missing", "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := ReleaseSource{Repo: "owner/name", Client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/owner/name/releases/download/v1.2.4/checksums.txt":
					return releaseResponse(test.checksum + "  " + asset + "\n"), nil
				case "/owner/name/releases/download/v1.2.4/" + asset:
					return releaseResponse("binary"), nil
				default:
					t.Fatalf("unexpected release URL %s", r.URL)
					return nil, nil
				}
			})}}
			dir := t.TempDir()
			got, err := source.Download(t.Context(), candidate, dir)
			if (err != nil) != test.wantErr {
				t.Fatalf("download %+v, %v", got, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if test.wantErr && len(entries) != 0 {
				t.Fatalf("failed download left %+v", entries)
			}
			if !test.wantErr && (len(entries) != 1 || got.Digest != test.checksum) {
				t.Fatalf("download = %+v, %d files", got, len(entries))
			}
		})
	}
}

func TestReleaseAssetNamesIncludeArm64(t *testing.T) {
	for goos, want := range map[string]string{
		"linux":   "pih_1.2.3_linux_arm64",
		"windows": "pih_1.2.3_windows_arm64.exe",
	} {
		got, err := assetName("1.2.3", goos, "arm64")
		if err != nil || got != want {
			t.Errorf("%s arm64 asset = %q, %v; want %q", goos, got, err, want)
		}
	}
}
