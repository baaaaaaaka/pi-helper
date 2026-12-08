package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxPiSettings = 4 << 20

// PiDefaults is the global settings file shared by pih and the Pi CLI.
type PiDefaults struct{ AgentDir string }

func (d PiDefaults) ReadDefaults() (string, string, error) {
	settings, err := readPiSettings(filepath.Join(d.AgentDir, "settings.json"))
	if err != nil {
		return "", "", err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return "", "", err
	}
	var selected struct {
		Provider string `json:"defaultProvider"`
		Model    string `json:"defaultModel"`
		Effort   string `json:"defaultThinkingLevel"`
	}
	if err := json.Unmarshal(data, &selected); err != nil {
		return "", "", err
	}
	if selected.Provider == "" || selected.Model == "" {
		return "", selected.Effort, nil
	}
	return selected.Provider + "/" + selected.Model, selected.Effort, nil
}

func (d PiDefaults) WriteDefaults(model, effort string) error {
	if model == "default" {
		model = ""
	}
	provider, id, ok := strings.Cut(model, "/")
	if model != "" && (!ok || provider == "" || id == "") {
		return fmt.Errorf("Pi model %q must specify its provider", model)
	}
	return EditPiSettings(d.AgentDir, func(settings map[string]json.RawMessage) {
		setPiSetting(settings, "defaultProvider", provider)
		setPiSetting(settings, "defaultModel", id)
		setPiSetting(settings, "defaultThinkingLevel", effort)
	})
}

func setPiSetting(settings map[string]json.RawMessage, key, value string) {
	if value == "" {
		delete(settings, key)
		return
	}
	// A string always marshals successfully.
	settings[key], _ = json.Marshal(value)
}

// EditPiSettings uses the same lock directory as Pi's native settings writer.
func EditPiSettings(agentDir string, update func(map[string]json.RawMessage)) (err error) {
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
	settings, err := readPiSettings(path)
	if err != nil {
		return err
	}
	before, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	update(settings)
	after, err := json.Marshal(settings)
	if err != nil || bytes.Equal(before, after) {
		return err
	}
	target, err := filepath.EvalSymlinks(path)
	switch {
	case err == nil:
		path = target
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	body, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return publishPiSettings(path, append(body, '\n'))
}

func readPiSettings(path string) (_ map[string]json.RawMessage, err error) {
	settings := make(map[string]json.RawMessage)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	data, err := io.ReadAll(io.LimitReader(f, maxPiSettings+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPiSettings {
		return nil, fmt.Errorf("Pi settings exceed %d bytes", maxPiSettings)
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

func publishPiSettings(path string, body []byte) (err error) {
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
