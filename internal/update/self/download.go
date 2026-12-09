package self

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const maxChecksumBytes = 64 << 10

type Download struct {
	Path   string
	Digest string
}

// Download checks the release digest before returning the candidate path.
// The caller removes the file after installing or staging it.
func (s ReleaseSource) Download(ctx context.Context, candidate AutoUpdateCandidate, dir string) (Download, error) {
	if err := validateDownload(candidate); err != nil {
		return Download{}, err
	}
	return s.download(ctx, candidate.TagName, candidate.Asset, dir, maxBinaryBytes)
}

func (s ReleaseSource) DownloadBundle(ctx context.Context, candidate AutoUpdateCandidate, dir string) (Download, error) {
	if err := validateDownload(candidate); err != nil {
		return Download{}, err
	}
	name := "pih_runtime_" + normalizeVersion(candidate.TagName) + ".tar.gz"
	return s.download(ctx, candidate.TagName, name, dir, maxBundleBytes)
}

func (s ReleaseSource) download(ctx context.Context, tag, asset, dir string, limit int64) (artifact Download, err error) {
	repo, err := s.endpoints()
	if err != nil {
		return artifact, err
	}
	base := "https://github.com/" + repo + "/releases/download/" + url.PathEscape(tag) + "/"
	checksum, err := s.checksum(ctx, base, asset)
	if err != nil {
		return artifact, err
	}
	resp, err := s.request(ctx, base+url.PathEscape(asset), "application/octet-stream")
	if err != nil {
		return artifact, err
	}
	defer resp.Body.Close()
	if err := successfulDownload(resp); err != nil {
		return artifact, err
	}
	file, err := os.CreateTemp(dir, ".pih-download-*")
	if err != nil {
		return artifact, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(file.Name()))
		}
	}()
	n, copyErr := io.Copy(file, io.LimitReader(resp.Body, limit+1))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return artifact, err
	}
	if n == 0 || n > limit {
		return artifact, errors.New("invalid pih release asset size")
	}
	if err := verifyDigest(file.Name(), checksum); err != nil {
		return artifact, err
	}
	return Download{Path: file.Name(), Digest: checksum}, nil
}

func validateDownload(candidate AutoUpdateCandidate) error {
	version, ok := NormalizeVersion(candidate.TagName)
	if !ok || (candidate.TagName != version && candidate.TagName != strings.TrimPrefix(version, "v")) {
		return errors.New("invalid pih release tag")
	}
	if candidate.Asset == "" || strings.ContainsAny(candidate.Asset, "/\\\x00\r\n") || filepath.Base(candidate.Asset) != candidate.Asset ||
		!strings.HasPrefix(candidate.Asset, "pih_"+strings.TrimPrefix(version, "v")+"_") {
		return errors.New("invalid pih release asset")
	}
	return nil
}

func (s ReleaseSource) checksum(ctx context.Context, base, asset string) (string, error) {
	resp, err := s.request(ctx, base+"checksums.txt", "text/plain")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := successfulDownload(resp); err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxChecksumBytes {
		return "", errors.New("pih release checksums are too large")
	}
	digest := parseChecksums(data)[asset]
	raw, err := hex.DecodeString(digest)
	if err != nil || len(raw) != 32 {
		return "", fmt.Errorf("pih release checksum missing or invalid for %s", asset)
	}
	return strings.ToLower(digest), nil
}

func successfulDownload(resp *http.Response) error {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download pih release: %s", resp.Status)
	}
	return nil
}

func parseChecksums(raw []byte) map[string]string {
	out := make(map[string]string)
	lines := strings.Split(string(raw), "\n")
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		fields := strings.Fields(ln)
		if len(fields) < 2 {
			continue
		}
		sha := fields[0]
		name := fields[len(fields)-1]
		if len(sha) >= 32 && name != "" {
			out[name] = sha
		}
	}
	return out
}
