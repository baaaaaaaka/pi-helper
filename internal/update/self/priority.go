package self

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

const (
	AutoUpdatePriorityP0 AutoUpdatePriority = "p0"
	AutoUpdatePriorityP1 AutoUpdatePriority = "p1"
	AutoUpdatePriorityP2 AutoUpdatePriority = "p2"

	DefaultAutoUpdateCheckInterval = 30 * time.Minute
	AutoUpdateP1Delay              = 48 * time.Hour
)

var (
	releaseMetadataRE      = regexp.MustCompile(`(?s)<!--\s*pih-release:\s*(\{.*?\})\s*-->`)
	releasePriorityAssetRE = regexp.MustCompile(`^pih-auto-update-(p[012])(?:\.(?:txt|json))?$`)
)

type AutoUpdatePriority string

type GitHubRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	Priority    string    `json:"priority,omitempty"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

type AutoUpdateCandidate struct {
	TagName     string
	Version     string
	Priority    AutoUpdatePriority
	PublishedAt time.Time
	EligibleAt  time.Time
	Asset       string
}

type AutoUpdateSelection struct {
	Candidate     *AutoUpdateCandidate
	NextCheckAt   time.Time
	Scanned       int
	EligibleCount int
}

type UpdateMode uint8

const (
	AutomaticStable UpdateMode = iota
	AutomaticPrerelease
	ManualStable
	ManualPrerelease
)

const (
	maxReleases      = 1000
	maxReleaseAssets = 1000
	maxReleaseNotes  = 1 << 20
)

type AutoUpdateSelectionOptions struct {
	InstalledVersion string
	Now              time.Time
	GOOS             string
	GOARCH           string
	Mode             UpdateMode
}

func SelectAutoUpdateCandidate(releases []GitHubRelease, opts AutoUpdateSelectionOptions) AutoUpdateSelection {
	releases = releases[:min(len(releases), maxReleases)]
	result := AutoUpdateSelection{Scanned: len(releases), NextCheckAt: opts.Now.Add(DefaultAutoUpdateCheckInterval)}
	local := normalizeVersion(opts.InstalledVersion)
	if opts.Now.IsZero() || local == "" || opts.Mode > ManualPrerelease {
		return result
	}
	for _, rel := range releases {
		candidate, ok := releaseCandidate(rel, local, opts)
		if !ok {
			continue
		}
		if opts.Now.Before(candidate.EligibleAt) {
			if candidate.EligibleAt.Before(result.NextCheckAt) {
				result.NextCheckAt = candidate.EligibleAt
			}
			continue
		}
		result.EligibleCount++
		if result.Candidate == nil || compareVersion(candidate.Version, result.Candidate.Version) > 0 {
			result.Candidate = &candidate
		}
	}
	return result
}

func releaseCandidate(rel GitHubRelease, local string, opts AutoUpdateSelectionOptions) (AutoUpdateCandidate, bool) {
	tag := strings.TrimSpace(rel.TagName)
	version := normalizeVersion(tag)
	if rel.Draft || compareVersion(version, local) <= 0 {
		return AutoUpdateCandidate{}, false
	}
	if releaseIsPrerelease(rel, version) && opts.Mode != AutomaticPrerelease && opts.Mode != ManualPrerelease {
		return AutoUpdateCandidate{}, false
	}
	asset, err := assetName(version, opts.GOOS, opts.GOARCH)
	if err != nil || !releaseHasAsset(rel, asset) {
		return AutoUpdateCandidate{}, false
	}
	priority := ReleaseAutoUpdatePriority(rel)
	eligibleAt, ok := autoUpdateEligibleAt(priority, rel.PublishedAt, opts.Mode)
	return AutoUpdateCandidate{
		TagName: tag, Version: version, Priority: priority, PublishedAt: rel.PublishedAt, EligibleAt: eligibleAt, Asset: asset,
	}, ok
}

func ParseAutoUpdatePriority(body string) AutoUpdatePriority {
	if priority, ok := parseAutoUpdatePriorityBody(body); ok {
		return priority
	}
	return AutoUpdatePriorityP2
}

func ReleaseAutoUpdatePriority(rel GitHubRelease) AutoUpdatePriority {
	var values []AutoUpdatePriority
	if priority, ok := parseAutoUpdatePriorityValue(rel.Priority); ok {
		values = append(values, priority)
	}
	if priority, ok := parseAutoUpdatePriorityAsset(rel.Assets); ok {
		values = append(values, priority)
	}
	if priority, ok := parseAutoUpdatePriorityBody(rel.Body); ok {
		values = append(values, priority)
	}
	if len(values) == 0 {
		return AutoUpdatePriorityP2
	}
	first := values[0]
	for _, value := range values[1:] {
		if value != first {
			return AutoUpdatePriorityP2
		}
	}
	return first
}

func parseAutoUpdatePriorityBody(body string) (AutoUpdatePriority, bool) {
	if len(body) > maxReleaseNotes {
		return "", false
	}
	matches := releaseMetadataRE.FindAllStringSubmatch(body, 2)
	if len(matches) != 1 {
		return "", false
	}
	var payload struct {
		AutoUpdatePriority string `json:"auto_update_priority"`
		Priority           string `json:"priority"`
	}
	if err := json.Unmarshal([]byte(matches[0][1]), &payload); err != nil {
		return "", false
	}
	value := strings.TrimSpace(payload.AutoUpdatePriority)
	if value == "" {
		value = strings.TrimSpace(payload.Priority)
	}
	return parseAutoUpdatePriorityValue(value)
}

func parseAutoUpdatePriorityAsset(assets []struct {
	Name string `json:"name"`
}) (AutoUpdatePriority, bool) {
	var values []AutoUpdatePriority
	for _, asset := range assets[:min(len(assets), maxReleaseAssets)] {
		matches := releasePriorityAssetRE.FindStringSubmatch(strings.TrimSpace(asset.Name))
		if len(matches) != 2 {
			continue
		}
		priority, ok := parseAutoUpdatePriorityValue(matches[1])
		if ok {
			values = append(values, priority)
		}
	}
	if len(values) != 1 {
		return "", false
	}
	return values[0], true
}

func parseAutoUpdatePriorityValue(value string) (AutoUpdatePriority, bool) {
	switch AutoUpdatePriority(strings.ToLower(strings.TrimSpace(value))) {
	case AutoUpdatePriorityP0:
		return AutoUpdatePriorityP0, true
	case AutoUpdatePriorityP1:
		return AutoUpdatePriorityP1, true
	case AutoUpdatePriorityP2:
		return AutoUpdatePriorityP2, true
	default:
		return "", false
	}
}

func autoUpdateEligibleAt(priority AutoUpdatePriority, publishedAt time.Time, mode UpdateMode) (time.Time, bool) {
	if publishedAt.IsZero() {
		return time.Time{}, false
	}
	if mode == ManualStable || mode == ManualPrerelease {
		return publishedAt, true
	}
	switch priority {
	case AutoUpdatePriorityP0:
		return publishedAt, true
	case AutoUpdatePriorityP1:
		return publishedAt.Add(AutoUpdateP1Delay), true
	default:
		return time.Time{}, false
	}
}

func isAutoUpdatePrereleaseVersion(version string) bool {
	parsed, ok := parseComparableVersion(version)
	return ok && parsed.prerelease != ""
}

func releaseIsPrerelease(rel GitHubRelease, version string) bool {
	return rel.Prerelease || isAutoUpdatePrereleaseVersion(version)
}

func releaseHasAsset(rel GitHubRelease, asset string) bool {
	if strings.TrimSpace(asset) == "" {
		return false
	}
	for _, candidate := range rel.Assets[:min(len(rel.Assets), maxReleaseAssets)] {
		if candidate.Name == asset {
			return true
		}
	}
	return false
}

func BuildReleasePriorityMarker(priority AutoUpdatePriority) string {
	switch priority {
	case AutoUpdatePriorityP0, AutoUpdatePriorityP1, AutoUpdatePriorityP2:
	default:
		priority = AutoUpdatePriorityP2
	}
	return `<!-- pih-release: {"auto_update_priority":"` + string(priority) + `"} -->`
}
