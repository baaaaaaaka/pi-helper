package provider

import (
	"fmt"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/secrets"
)

const maxImportBytes = 64 << 10

// ImportKey reads the approved plan's optional credential import.
func (p Plan) ImportKey(lookup func(string) (string, bool)) (string, bool, error) {
	spec := p.manifest.Secret.Import
	if spec == nil {
		return "", false, nil
	}
	var key string
	if spec.Environment != "" {
		if lookup == nil {
			return "", false, fmt.Errorf("provider secret import requires environment lookup")
		}
		value, ok := lookup(spec.Environment)
		if !ok || value == "" {
			return "", false, nil
		}
		key = value
	} else {
		raw, err := readFile(spec.File, maxImportBytes)
		if err != nil {
			return "", false, fmt.Errorf("import provider secret file: %w", err)
		}
		key = strings.TrimSpace(string(raw))
	}
	if err := secrets.Validate(p.manifest.Secret.Name, key); err != nil {
		return "", false, err
	}
	return key, true, nil
}
