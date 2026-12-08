package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func configureManagedPiUpdate(agentDir string) (err error) {
	if err := os.MkdirAll(agentDir, 0700); err != nil {
		return err
	}
	path := filepath.Join(agentDir, "settings.json")
	// Pi uses a directory lock for settings. Take the same lock so native
	// settings writes cannot race with this read, merge and publication.
	lock := path + ".lock"
	if err := os.Mkdir(lock, 0700); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(lock)) }()
	settings, err := loadPiUpdateSettings(path)
	if err != nil {
		return err
	}
	const command = `["pih","--upgrade-pi","{version}"]`
	if _, userSetting := settings["selfUpdateCommand"]; userSetting {
		return nil
	}
	target, err := filepath.EvalSymlinks(path)
	switch {
	case err == nil:
		path = target
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	settings["selfUpdateCommand"] = json.RawMessage(command)
	body, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return publishPiUpdateSettings(path, append(body, '\n'))
}

func loadPiUpdateSettings(path string) (_ map[string]json.RawMessage, err error) {
	settings := make(map[string]json.RawMessage)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	data, err := io.ReadAll(io.LimitReader(f, maxPiOutput+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPiOutput {
		return nil, fmt.Errorf("Pi settings exceed %d bytes", maxPiOutput)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, err
	}
	if settings == nil {
		return nil, errors.New("Pi settings must be a JSON object")
	}
	return settings, nil
}

func publishPiUpdateSettings(path string, body []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".pih-pi-settings-*")
	if err != nil {
		return err
	}
	defer func() {
		if clean := os.Remove(f.Name()); !errors.Is(clean, os.ErrNotExist) {
			err = errors.Join(err, clean)
		}
	}()
	_, err = f.Write(body)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
