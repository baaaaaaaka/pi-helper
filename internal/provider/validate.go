package provider

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/secrets"
	"golang.org/x/net/http/httpguts"
)

func validImport(v *SecretImport) bool {
	switch {
	case v == nil:
		return true
	case v.Environment != "":
		return v.File == "" && secrets.ValidName(v.Environment)
	default:
		return filepath.IsAbs(v.File)
	}
}

func validateHeaders(headers map[string]string) error {
	if len(headers) > maxFields {
		return errors.New("too many request headers")
	}
	seen := make(map[string]bool, len(headers))
	for name, value := range headers {
		key := http.CanonicalHeaderKey(name)
		if !httpguts.ValidHeaderFieldName(key) || !httpguts.ValidHeaderFieldValue(value) || seen[key] || unsafeHeader(key, value) {
			return fmt.Errorf("invalid request header %q", name)
		}
		seen[key] = true
	}
	return nil
}

func unsafeHeader(key, value string) bool {
	switch key {
	case "Host", "Authorization", "Proxy-Authorization", "Connection", "Transfer-Encoding", "Content-Length", "Upgrade", "Trailer", "Te":
		return true
	}
	// Pi resolves command and environment substitutions in header values.
	return strings.ContainsAny(value, "$\r\n\x00") || strings.HasPrefix(strings.TrimSpace(value), "!")
}

func validateCatalog(c Catalog) error {
	if _, err := Origin(c.URL); err != nil {
		return err
	}
	raw, err := hex.DecodeString(c.SHA256)
	if len(raw) != 32 || err != nil {
		return errors.New("invalid catalog sha256")
	}
	return nil
}

func (m Manifest) validateModels(models []Model) error {
	if len(models) == 0 || len(models) > maxModels {
		return errors.New("invalid number of models")
	}
	byID := make(map[string]Model, len(models))
	for _, model := range models {
		if err := model.validate(m.Origins); err != nil {
			return fmt.Errorf("invalid model %q: %w", model.ID, err)
		}
		if _, exists := byID[model.ID]; exists {
			return fmt.Errorf("duplicate model %q", model.ID)
		}
		byID[model.ID] = model
	}
	recommended, err := knownModels(m.Recommended, byID)
	if err != nil {
		return err
	}
	if !recommended[m.DefaultModel] || !slices.Contains(AvailableLevels(byID[m.DefaultModel], nil), m.DefaultThinkingLevel) {
		return errors.New("invalid recommended default model or thinking level")
	}
	if _, err := knownModels(m.Probe.Generate, byID); err != nil {
		return err
	}
	for _, id := range m.Probe.Generate {
		if !recommended[id] {
			return fmt.Errorf("probe model %q is not recommended", id)
		}
	}
	return nil
}

func knownModels(ids []string, models map[string]Model) (map[string]bool, error) {
	if len(ids) > maxModels {
		return nil, errors.New("too many model references")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if _, ok := models[id]; !ok || seen[id] {
			return nil, fmt.Errorf("unknown or duplicate model %q", id)
		}
		seen[id] = true
	}
	return seen, nil
}

func (m Model) validate(origins []string) error {
	if !m.validIdentity() {
		return errors.New("invalid model identity or token limits")
	}
	if m.API != "" && !secrets.ValidName(m.API) {
		return errors.New("invalid model API")
	}
	if m.BaseURL != "" {
		if err := checkOrigin(m.BaseURL, origins); err != nil {
			return err
		}
	}
	if err := validateHeaders(m.Headers); err != nil {
		return err
	}
	if len(m.Compat) > maxFields || !validCost(m.Cost) || !validInput(m.Input) || !validMap(m.ThinkingLevelMap) {
		return errors.New("invalid model properties")
	}
	return nil
}

func (m Model) validIdentity() bool {
	const maxModelID = 512
	return m.ID != "" && len(m.ID) <= maxModelID && !strings.ContainsAny(m.ID, "\x00\r\n") &&
		m.ContextWindow > 0 && m.MaxTokens > 0 && m.MaxTokens <= m.ContextWindow
}

func validCost(c *Cost) bool {
	if c == nil {
		return true
	}
	for _, v := range []float64{c.Input, c.Output, c.CacheRead, c.CacheWrite} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func validInput(input []string) bool {
	return len(input) == 0 || slices.Equal(input, []string{"text"}) ||
		slices.Equal(input, []string{"text", "image"}) || slices.Equal(input, []string{"image", "text"})
}

func validMap(levels map[Level]*string) bool {
	if len(levels) > 7 {
		return false
	}
	for level, value := range levels {
		if !level.valid() || (value != nil && (*value == "" || len(*value) > 128)) {
			return false
		}
	}
	return true
}
