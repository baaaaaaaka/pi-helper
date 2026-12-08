// Package provider installs, verifies and synchronizes Pi provider packages.
package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/baaaaaaaka/pi-helper/internal/secrets"
)

const (
	maxPackageBytes = 2 << 20
	maxModels       = 2048
	maxOrigins      = 32
	maxProbes       = 8
	maxFields       = 128
)

type Manifest struct {
	SchemaVersion        int                        `json:"schemaVersion"`
	ID                   string                     `json:"id"`
	Version              string                     `json:"version"`
	Name                 string                     `json:"name"`
	API                  string                     `json:"api"`
	BaseURL              string                     `json:"baseUrl"`
	Origins              []string                   `json:"origins"`
	Secret               Secret                     `json:"secret"`
	Models               []Model                    `json:"models,omitempty"`
	Catalog              *Catalog                   `json:"catalog,omitempty"`
	Headers              map[string]string          `json:"headers,omitempty"`
	Compat               map[string]json.RawMessage `json:"compat,omitempty"`
	AuthHeader           bool                       `json:"authHeader,omitempty"`
	Recommended          []string                   `json:"recommended"`
	DefaultModel         string                     `json:"defaultModel"`
	DefaultThinkingLevel Level                      `json:"defaultThinkingLevel"`
	Probe                Probe                      `json:"probe"`
}

type Secret struct {
	Name   string        `json:"name"`
	Hint   string        `json:"hint"`
	Import *SecretImport `json:"import,omitempty"`
}

type SecretImport struct {
	Environment string `json:"environment,omitempty"`
	File        string `json:"file,omitempty"`
}

type Catalog struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

type Model struct {
	ID               string                     `json:"id"`
	Name             string                     `json:"name,omitempty"`
	API              string                     `json:"api,omitempty"`
	BaseURL          string                     `json:"baseUrl,omitempty"`
	Reasoning        bool                       `json:"reasoning"`
	ThinkingLevelMap map[Level]*string          `json:"thinkingLevelMap,omitempty"`
	ContextWindow    int                        `json:"contextWindow"`
	MaxTokens        int                        `json:"maxTokens"`
	Input            []string                   `json:"input,omitempty"`
	Cost             *Cost                      `json:"cost,omitempty"`
	Headers          map[string]string          `json:"headers,omitempty"`
	Compat           map[string]json.RawMessage `json:"compat,omitempty"`
	RequiresProxy    bool                       `json:"requiresProxy,omitempty"`
}

type Cost struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
}

type Probe struct {
	List          string   `json:"list"`
	Generate      []string `json:"generate"`
	ListKeyHeader string   `json:"listKeyHeader,omitempty"`
}

func Decode(r io.Reader) (Manifest, error) {
	var m Manifest
	err := decodeBounded(r, &m)
	if err == nil {
		err = m.validate()
	}
	return m, err
}

func decodeBounded(r io.Reader, dst any) error {
	data, err := io.ReadAll(io.LimitReader(r, maxPackageBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxPackageBytes {
		return errors.New("provider package is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("extra data after provider package")
	}
	return nil
}

func (m Manifest) validate() error {
	if m.SchemaVersion != 1 || !secrets.ValidName(m.ID) || !secrets.ValidName(m.Version) || m.Name == "" || !secrets.ValidName(m.API) {
		return errors.New("invalid provider package identity or schema")
	}
	if !secrets.ValidName(m.Secret.Name) || m.Secret.Hint == "" || !validImport(m.Secret.Import) {
		return errors.New("invalid provider secret declaration")
	}
	if err := m.validateTargets(); err != nil {
		return err
	}
	if err := validateHeaders(m.Headers); err != nil {
		return err
	}
	if len(m.Compat) > maxFields {
		return errors.New("too many provider compatibility fields")
	}
	if m.Catalog != nil {
		if len(m.Models) != 0 {
			return errors.New("use either inline models or a catalog")
		}
		if err := checkOrigin(m.Catalog.URL, m.Origins); err != nil {
			return err
		}
		return validateCatalog(*m.Catalog)
	}
	return m.validateModels(m.Models)
}

func (m Manifest) validateTargets() error {
	if len(m.Origins) == 0 || len(m.Origins) > maxOrigins {
		return errors.New("invalid number of approved origins")
	}
	seen := make(map[string]bool, len(m.Origins))
	for _, addr := range m.Origins {
		origin, err := Origin(addr)
		if err != nil || addr != origin || seen[origin] {
			return fmt.Errorf("invalid or duplicate canonical origin %q", addr)
		}
		seen[origin] = true
	}
	for _, addr := range []string{m.BaseURL, m.Probe.List} {
		if err := checkOrigin(addr, m.Origins); err != nil {
			return err
		}
	}
	switch m.Probe.ListKeyHeader {
	case "", "Authorization", "X-Api-Key", "X-Goog-Api-Key":
	default:
		return errors.New("invalid model listing key header")
	}
	if len(m.Probe.Generate) == 0 || len(m.Probe.Generate) > maxProbes {
		return errors.New("invalid number of generation probes")
	}
	return nil
}
