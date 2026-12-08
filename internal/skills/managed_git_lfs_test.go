package skills

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitLFSArchiveForRuntimeCommonPlatforms(t *testing.T) {
	for _, tc := range []struct {
		goos     string
		goarch   string
		filename string
		format   string
	}{
		{goos: "linux", goarch: "amd64", filename: "git-lfs-linux-amd64-v3.7.1.tar.gz", format: "tar.gz"},
		{goos: "linux", goarch: "arm64", filename: "git-lfs-linux-arm64-v3.7.1.tar.gz", format: "tar.gz"},
		{goos: "darwin", goarch: "arm64", filename: "git-lfs-darwin-arm64-v3.7.1.zip", format: "zip"},
		{goos: "windows", goarch: "amd64", filename: "git-lfs-windows-amd64-v3.7.1.zip", format: "zip"},
	} {
		t.Run(tc.goos+"-"+tc.goarch, func(t *testing.T) {
			archive, err := gitLFSArchiveForRuntime(tc.goos, tc.goarch)
			if err != nil {
				t.Fatalf("gitLFSArchiveForRuntime: %v", err)
			}
			if archive.Filename != tc.filename || archive.Format != tc.format {
				t.Fatalf("archive = %#v, want %s/%s", archive, tc.filename, tc.format)
			}
			if len(archive.SHA256) != 64 {
				t.Fatalf("checksum len = %d, want 64", len(archive.SHA256))
			}
		})
	}
}

func TestEnvWithPathPrefixIncludesManagedDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "git-lfs")
	env := envWithPathPrefix(dir)
	if !envHasPathDir(env, dir) {
		t.Fatalf("PATH env %v does not include %s", env, dir)
	}
}

func TestEnsureManagedGitLFSRespectsDisableEnv(t *testing.T) {
	t.Setenv(managedSkillToolsEnvOff, "1")
	_, err := ensureManagedGitLFS(t.Context(), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("ensureManagedGitLFS disabled error = %v", err)
	}
}

func TestDownloadManagedGitLFSArchiveOffline(t *testing.T) {
	const payload = "abc"
	const digest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	client := &http.Client{Transport: staticGitLFSTransport{}}
	archive := filepath.Join(t.TempDir(), "archive")
	if err := downloadManagedGitLFSArchive(t.Context(), client, "https://example.invalid/git-lfs", archive); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, archive); got != payload {
		t.Fatalf("archive = %q", got)
	}
	if err := verifyFileSHA256(archive, digest); err != nil {
		t.Fatal(err)
	}
}

type staticGitLFSTransport struct{}

func (staticGitLFSTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("abc"))}, nil
}
