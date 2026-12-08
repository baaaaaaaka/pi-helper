package self

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	releasePageSize    = 100
	releasePageLimit   = maxReleases / releasePageSize
	maxReleaseResponse = 2 << 20
)

// ReleaseSource uses the caller's HTTP client, including its proxy and timeout.
type ReleaseSource struct {
	Client *http.Client
	Repo   string
}

func (s ReleaseSource) endpoints() (string, error) {
	owner, name, ok := strings.Cut(s.Repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("invalid pih release repository %q", s.Repo)
	}
	return url.PathEscape(owner) + "/" + url.PathEscape(name), nil
}

func (s ReleaseSource) List(ctx context.Context) ([]GitHubRelease, error) {
	repo, err := s.endpoints()
	if err != nil {
		return nil, err
	}
	var releases []GitHubRelease
	for page := 1; page <= releasePageLimit; page++ {
		endpoint := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=%d&page=%d", repo, releasePageSize, page)
		response, err := s.request(ctx, endpoint, "application/vnd.github+json")
		if err != nil {
			return nil, err
		}
		var batch []GitHubRelease
		if err := decodeReleaseResponse(response, &batch); err != nil {
			return nil, err
		}
		releases = append(releases, batch[:min(len(batch), releasePageSize)]...)
		if !hasNextLink(response.Header.Get("Link")) {
			break
		}
	}
	return releases, nil
}

// Index reads the static release index used by background update checks.
func (s ReleaseSource) Index(ctx context.Context, endpoint string) ([]GitHubRelease, error) {
	repo, err := s.endpoints()
	if err != nil {
		return nil, err
	}
	if endpoint == "" {
		endpoint = "https://raw.githubusercontent.com/" + repo + "/auto-update-index/update-index.json"
	}
	response, err := s.request(ctx, endpoint, "application/json")
	if err != nil {
		return nil, err
	}
	var index releaseIndex
	if err := decodeReleaseResponse(response, &index); err != nil {
		return nil, err
	}
	if index.Version != 1 || (index.Repo != "" && !strings.EqualFold(index.Repo, s.Repo)) {
		return nil, fmt.Errorf("invalid pih release index version %d or repository %q", index.Version, index.Repo)
	}
	return index.Releases[:min(len(index.Releases), maxReleases)], nil
}

func (s ReleaseSource) request(ctx context.Context, endpoint, accept string) (*http.Response, error) {
	if s.Client == nil {
		return nil, fmt.Errorf("pih release HTTP client is required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "pih")
	req.Header.Set("Accept", accept)
	return s.Client.Do(req)
}

func decodeReleaseResponse(response *http.Response, out any) error {
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxReleaseResponse+1))
	if err != nil {
		return err
	}
	if len(body) > maxReleaseResponse {
		return fmt.Errorf("pih release response is too large")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("release list failed: %s: %s", response.Status, strings.TrimSpace(string(body[:min(len(body), 300)])))
	}
	return json.Unmarshal(body, out)
}

type releaseIndex struct {
	Version  int             `json:"version"`
	Repo     string          `json:"repo"`
	Releases []GitHubRelease `json:"releases"`
}

func hasNextLink(linkHeader string) bool {
	for _, part := range strings.Split(linkHeader, ",") {
		pieces := strings.Split(part, ";")
		if len(pieces) < 2 {
			continue
		}
		for _, piece := range pieces[1:] {
			if strings.TrimSpace(piece) == `rel="next"` {
				return true
			}
		}
	}
	return false
}
