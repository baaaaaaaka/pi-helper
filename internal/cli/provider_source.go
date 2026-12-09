package cli

import (
	"errors"
	"net/url"
	"path/filepath"
	"strings"
)

// Keep an absolute path in the provider ledger so sync can run from any directory.
func localPackagePath(source string) (string, error) {
	if source == "" {
		return "", errors.New("provider package source is required")
	}
	if filepath.IsAbs(source) || filepath.VolumeName(source) != "" {
		return filepath.Abs(source)
	}
	scheme, _, _ := strings.Cut(source, ":")
	switch strings.ToLower(scheme) {
	case "http", "https", "git+https":
		return "", nil
	case "file":
		return fileURLPath(source)
	}
	if strings.Contains(source, "://") {
		return "", errors.New("provider package source requires a local path or an HTTP(S) URL")
	}
	return filepath.Abs(source)
}

func fileURLPath(source string) (string, error) {
	u, err := url.Parse(source)
	if err != nil || u.Opaque != "" || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(source, "#") || strings.HasPrefix(u.Path, "//") {
		return "", errors.New("provider file URL requires an absolute local path without credentials, query or fragment")
	}
	path := filepath.FromSlash(u.Path)
	if rest := strings.TrimPrefix(u.Path, "/"); filepath.VolumeName(filepath.FromSlash(rest)) != "" {
		path = filepath.FromSlash(rest)
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("provider file URL requires an absolute local path")
	}
	return filepath.Clean(path), nil
}
