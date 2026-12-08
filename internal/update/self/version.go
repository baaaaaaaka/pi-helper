package self

import (
	"cmp"
	"fmt"
	"strings"

	"golang.org/x/mod/semver"
)

const (
	maxVersionLength      = 512
	versionCompareInvalid = -2
)

func NormalizeVersion(value string) (string, bool) {
	if len(value) > maxVersionLength {
		return "", false
	}
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return "", false
	}
	value = fields[0]
	if !strings.HasPrefix(value, "v") {
		value = "v" + value
	}
	if !semver.IsValid(value) {
		return "", false
	}
	return value, true
}

func BinaryName(goos string) string {
	if strings.EqualFold(strings.TrimSpace(goos), "windows") {
		return "pih.exe"
	}
	return "pih"
}

func normalizeVersion(v string) string {
	normalized, _ := NormalizeVersion(v)
	return strings.TrimPrefix(normalized, "v")
}

func CompareVersions(left, right string) (int, bool) {
	cmp := compareVersion(left, right)
	return cmp, cmp != versionCompareInvalid
}

func compareVersion(left, right string) int {
	lv, lok := parseComparableVersion(left)
	rv, rok := parseComparableVersion(right)
	if !lok || !rok {
		return versionCompareInvalid
	}
	n := len(lv.parts)
	if len(rv.parts) > n {
		n = len(rv.parts)
	}
	for len(lv.parts) < n {
		lv.parts = append(lv.parts, "0")
	}
	for len(rv.parts) < n {
		rv.parts = append(rv.parts, "0")
	}
	for i := 0; i < n; i++ {
		if cmp := compareVersionNumber(lv.parts[i], rv.parts[i]); cmp != 0 {
			return cmp
		}
	}
	if lv.prerelease != rv.prerelease {
		if lv.prerelease == "" {
			return 1
		}
		if rv.prerelease == "" {
			return -1
		}
		return comparePrerelease(lv.prerelease, rv.prerelease)
	}
	return 0
}

type comparableVersion struct {
	parts      []string
	prerelease string
}

func parseComparableVersion(v string) (comparableVersion, bool) {
	if len(v) > maxVersionLength {
		return comparableVersion{}, false
	}
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return comparableVersion{}, false
	}
	if base, suffix, ok := strings.Cut(s, "-"); ok {
		s = base
		suffix = strings.TrimSpace(suffix)
		if buildBase, _, ok := strings.Cut(suffix, "+"); ok {
			suffix = strings.TrimSpace(buildBase)
		}
		return parseComparableVersionBase(s, suffix)
	}
	if base, _, ok := strings.Cut(s, "+"); ok {
		s = base
	}
	return parseComparableVersionBase(s, "")
}

func parseComparableVersionBase(base string, prerelease string) (comparableVersion, bool) {
	parts := strings.Split(base, ".")
	for _, p := range parts {
		if !versionNumber(p) {
			return comparableVersion{}, false
		}
	}
	return comparableVersion{parts: parts, prerelease: prerelease}, true
}

func comparePrerelease(left string, right string) int {
	leftIDs := prereleaseIdentifiers(left)
	rightIDs := prereleaseIdentifiers(right)
	n := len(leftIDs)
	if len(rightIDs) > n {
		n = len(rightIDs)
	}
	for i := 0; i < n; i++ {
		if i >= len(leftIDs) {
			return -1
		}
		if i >= len(rightIDs) {
			return 1
		}
		cmp := comparePrereleaseIdentifier(leftIDs[i], rightIDs[i])
		if cmp != 0 {
			return cmp
		}
	}
	return 0
}

func prereleaseIdentifiers(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool {
		return r == '.' || r == '-'
	})
}

func comparePrereleaseIdentifier(left string, right string) int {
	leftNumeric := versionNumber(left)
	rightNumeric := versionNumber(right)
	if leftNumeric && rightNumeric {
		return compareVersionNumber(left, right)
	}
	if leftNumeric != rightNumeric {
		if leftNumeric {
			return -1
		}
		return 1
	}
	return strings.Compare(left, right)
}

func versionNumber(value string) bool {
	return value != "" && strings.IndexFunc(value, func(ch rune) bool { return ch < '0' || ch > '9' }) == -1
}

func compareVersionNumber(left, right string) int {
	left = strings.TrimLeft(left, "0")
	right = strings.TrimLeft(right, "0")
	if len(left) != len(right) {
		return cmp.Compare(len(left), len(right))
	}
	return strings.Compare(left, right)
}

func assetName(version, goos, goarch string) (string, error) {
	osName := strings.ToLower(goos)
	archName := strings.ToLower(goarch)

	switch osName {
	case "linux", "darwin", "windows":
	default:
		return "", fmt.Errorf("unsupported OS %q", osName)
	}

	switch archName {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("unsupported architecture %q", archName)
	}

	if osName == "linux" && archName == "arm64" {
		return "", fmt.Errorf("linux arm64 release asset not published")
	}
	if osName == "windows" && archName == "arm64" {
		return "", fmt.Errorf("windows arm64 release asset not published")
	}

	name := fmt.Sprintf("pih_%s_%s_%s", version, osName, archName)
	if osName == "windows" {
		name += ".exe"
	}
	return name, nil
}
