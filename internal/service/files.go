package service

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxConfigBytes        = 256 << 10
	maxEnvironmentEntries = 128
	maxEnvironmentValue   = 8192
	maxEnvironmentBytes   = 24 << 10
	maxPathBytes          = 4096
)

func validateSpec(goos string, spec Spec) error {
	for _, p := range [...]string{spec.Executable, spec.WorkingDir} {
		if len(p) > maxPathBytes || !cleanString(p) || !hostAbsolute(goos, p) {
			return fmt.Errorf("invalid pih service path %q", p)
		}
	}
	if len(spec.Environment) > maxEnvironmentEntries {
		return errors.New("too many pih service environment entries")
	}
	total := 0
	for key, value := range spec.Environment {
		if !validEnvKey(key) || len(value) > maxEnvironmentValue || !cleanString(value) {
			return fmt.Errorf("invalid pih service environment entry %q", key)
		}
		total += len(key) + len(value) + 1
	}
	if total > maxEnvironmentBytes {
		return errors.New("pih service environment is too large")
	}
	return nil
}

func cleanString(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsAny(value, "\x00\r\n")
}

func validEnvKey(key string) bool {
	if len(key) == 0 || len(key) > maxEnvironmentValue || (key[0] >= '0' && key[0] <= '9') {
		return false
	}
	return strings.IndexFunc(key, func(r rune) bool {
		return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}) == -1
}

func environmentEntries(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		keys[i] = key + "=" + env[key]
	}
	return keys
}

func regularFile(path string) (bool, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	case !info.Mode().IsRegular():
		return false, fmt.Errorf("pih service configuration is not a regular file: %s", path)
	default:
		return true, nil
	}
}

func readConfig(path string) ([]byte, error) {
	installed, err := regularFile(path)
	if err != nil {
		return nil, err
	}
	if !installed {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if len(data) > maxConfigBytes {
		return nil, fmt.Errorf("pih service configuration too large: %s", path)
	}
	return data, nil
}

func writeConfig(path, content string) (err error) {
	old, err := readConfig(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && bytes.Equal(old, []byte(content)) {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pih-service-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, removeConfig(f.Name())) }()
	_, err = f.WriteString(content)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Rename(filepath.Base(f.Name()), filepath.Base(path))
}

func removeConfig(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
