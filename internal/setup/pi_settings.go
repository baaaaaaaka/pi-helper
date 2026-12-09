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
	"time"

	"github.com/gofrs/flock"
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
func EditPiSettings(agentDir string, update func(map[string]json.RawMessage)) error {
	return editPiSettings(agentDir, time.Now, update)
}

func editPiSettings(agentDir string, now func() time.Time, update func(map[string]json.RawMessage)) (err error) {
	if err := os.MkdirAll(agentDir, 0700); err != nil {
		return err
	}
	path := filepath.Join(agentDir, "settings.json")
	lock := path + ".lock"
	guard := flock.New(lock + ".pih")
	held, err := guard.TryLock()
	if err != nil {
		return err
	}
	if !held {
		return &os.PathError{Op: "lock", Path: lock, Err: os.ErrExist}
	}
	defer func() { err = errors.Join(err, guard.Close()) }()
	if err := takePiSettingsLock(lock, now); err != nil {
		return err
	}
	owner, err := os.OpenRoot(lock)
	if err != nil {
		return err
	}
	check := func() error { return checkPiSettingsLock(lock, owner) }
	defer func() { err = errors.Join(err, releasePiSettingsLock(lock, owner)) }()
	return editLockedPiSettings(path, update, check)
}

func releasePiSettingsLock(path string, owner *os.Root) error {
	checkErr := checkPiSettingsLock(path, owner)
	// The directory handle prevents Remove on Windows.
	if err := errors.Join(checkErr, owner.Close()); err != nil {
		return err
	}
	return os.Remove(path)
}

func editLockedPiSettings(path string, update func(map[string]json.RawMessage), check func() error) error {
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
	return writePiSettings(path, settings, check)
}

func checkPiSettingsLock(path string, owner *os.Root) error {
	original, err := owner.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(original, current) {
		return &os.PathError{Op: "check settings lock", Path: path, Err: os.ErrExist}
	}
	return nil
}

func writePiSettings(path string, settings map[string]json.RawMessage, check func() error) error {
	body, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return publishPiSettings(path, append(body, '\n'), check)
}

// Match the stale interval of Pi's proper-lockfile settings writer.
const piSettingsLockStale = 10 * time.Second

func takePiSettingsLock(path string, now func() time.Time) error {
	err := os.Mkdir(path, 0700)
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, statErr := os.Lstat(path)
	if errors.Is(statErr, os.ErrNotExist) {
		return os.Mkdir(path, 0700)
	}
	if statErr != nil {
		return statErr
	}
	if !info.IsDir() || now().Sub(info.ModTime()) <= piSettingsLockStale {
		return err
	}
	return replaceStalePiSettingsLock(path, info)
}

func replaceStalePiSettingsLock(path string, observed os.FileInfo) error {
	current, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return os.Mkdir(path, 0700)
	}
	if err != nil {
		return err
	}
	if !os.SameFile(observed, current) || !observed.ModTime().Equal(current.ModTime()) {
		return &os.PathError{Op: "mkdir", Path: path, Err: os.ErrExist}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Mkdir(path, 0700)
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

func publishPiSettings(path string, body []byte, check func() error) (err error) {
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
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	return os.Rename(f.Name(), path)
}
