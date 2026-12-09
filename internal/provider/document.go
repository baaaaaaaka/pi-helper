package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	maxModelsFile = 8 << 20
	maxProviders  = 256
)

type document struct {
	digest    string
	root      fields
	providers fields
}

func readDocument(path string) (document, error) {
	data, err := readFile(path, maxModelsFile)
	if errors.Is(err, os.ErrNotExist) {
		return document{root: make(fields), providers: make(fields)}, nil
	}
	if err != nil {
		return document{}, err
	}
	var root fields
	if err := json.Unmarshal(localJSON(data), &root); err != nil || root == nil {
		return document{}, fmt.Errorf("invalid Pi models.json: %s", path)
	}
	var providers fields
	if err := json.Unmarshal(root["providers"], &providers); err != nil || providers == nil || len(providers) > maxProviders {
		return document{}, errors.New("invalid Pi providers object")
	}
	return document{digest(data), root, providers}, nil
}

func (d document) provider(id string) (fields, error) {
	raw, present := d.providers[id]
	if !present {
		return nil, nil
	}
	var f fields
	if err := json.Unmarshal(raw, &f); err != nil || f == nil || len(f) > maxFields {
		return nil, fmt.Errorf("invalid local provider %q", id)
	}
	return f, nil
}

func (d document) withProvider(id string, f fields) ([]byte, error) {
	if _, present := d.providers[id]; !present && len(d.providers) >= maxProviders {
		return nil, errors.New("too many local providers")
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	d.providers[id] = raw
	d.root["providers"], err = json.Marshal(d.providers)
	if err != nil {
		return nil, err
	}
	result, err := json.MarshalIndent(d.root, "", "  ")
	if len(result)+1 > maxModelsFile {
		return nil, errors.New("models.json is too large")
	}
	return append(result, '\n'), err
}

// Pi accepts a BOM, line comments and trailing commas in models.json.
func localJSON(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if json.Valid(data) {
		return data
	}
	out := make([]byte, 0, len(data))
	quoted, escaped, comment := false, false, false
	last := -1
	for i, ch := range data {
		if comment {
			if ch == '\n' {
				comment = false
				out = append(out, ch)
			}
			continue
		}
		if quoted {
			out = append(out, ch)
			quoted = escaped || ch != '"'
			escaped = !escaped && ch == '\\'
			last = len(out) - 1
			continue
		}
		if ch == '/' && i+1 < len(data) && data[i+1] == '/' {
			comment = true
			continue
		}
		if trailingComma(out, last, ch) {
			out[last] = ' '
		}
		out = append(out, ch)
		if ch == '"' {
			quoted = true
		}
		if !jsonSpace(ch) {
			last = len(out) - 1
		}
	}
	return out
}

func trailingComma(out []byte, last int, next byte) bool {
	return last >= 0 && out[last] == ',' && (next == '}' || next == ']')
}

func jsonSpace(ch byte) bool { return ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' }

// ReadLocalPackage uses the same size limit as an HTTP package.
func ReadLocalPackage(path string) ([]byte, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	data, err := readFile(target, maxPackageBytes)
	if err != nil {
		return nil, fmt.Errorf("read provider manifest %q: %w", path, err)
	}
	return data, nil
}

func readFile(path string, limit int64) (_ []byte, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid file type or size")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid file type or size")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("file exceeds size limit")
	}
	return b, err
}
