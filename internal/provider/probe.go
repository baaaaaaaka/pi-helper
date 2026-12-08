package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// FetchSource loads a manifest or catalog without provider credentials.
// A Git source adapter must return the manifest at its configured repository path.
type FetchSource func(context.Context, string) ([]byte, error)

// GenerateProbe invokes the Pi adapter in an egress scope for the given target.
type GenerateProbe func(context.Context, ProbeModel) error

type ProbeModel struct {
	Provider   string                     `json:"provider"`
	API        string                     `json:"api"`
	BaseURL    string                     `json:"baseUrl"`
	Origins    []string                   `json:"origins"`
	Model      Model                      `json:"model"`
	Key        string                     `json:"key"`
	Headers    map[string]string          `json:"headers"`
	Compat     map[string]json.RawMessage `json:"compat,omitempty"`
	AuthHeader bool                       `json:"authHeader,omitempty"`
}

type probeTransport struct {
	transport http.RoundTripper
	origins   []string
}

func (t probeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := checkOrigin(r.URL.String(), t.origins); err != nil {
		return nil, err
	}
	resp, err := t.transport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, errors.Join(fmt.Errorf("provider redirect rejected (HTTP %d)", resp.StatusCode), resp.Body.Close())
	}
	return resp, nil
}

// HTTPSource uses the supplied transport and rejects redirects.
func HTTPSource(transport http.RoundTripper) FetchSource {
	return func(ctx context.Context, addr string) ([]byte, error) {
		origin, err := Origin(addr)
		if err != nil {
			return nil, err
		}
		return fetch(ctx, transport, addr, []string{origin}, nil)
	}
}

func fetch(ctx context.Context, transport http.RoundTripper, addr string, origins []string, headers http.Header) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, err
	}
	if transport == nil {
		return nil, errors.New("provider HTTP transport is required")
	}
	req.Header = headers
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	client := http.Client{Transport: probeTransport{transport, origins}, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	data, readErr := readResponse(res)
	return data, errors.Join(readErr, res.Body.Close())
}

func readResponse(res *http.Response) ([]byte, error) {
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("provider request failed (HTTP %d)", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxPackageBytes+1))
	if len(data) > maxPackageBytes {
		return nil, errors.New("provider response is too large")
	}
	return data, err
}

func (p *Manager) resolve(ctx context.Context, m Manifest) (Manifest, error) {
	if m.Catalog == nil {
		return m, nil
	}
	raw, err := p.fetch(ctx, m.Catalog.URL)
	if err != nil {
		return Manifest{}, err
	}
	if len(raw) > maxPackageBytes {
		return Manifest{}, errors.New("provider catalog is too large")
	}
	if !strings.EqualFold(digest(raw), m.Catalog.SHA256) {
		return Manifest{}, errors.New("provider catalog sha256 mismatch")
	}
	if err := decodeBounded(bytes.NewReader(raw), &m.Models); err != nil {
		return Manifest{}, err
	}
	return m, m.validateModels(m.Models)
}

func (p *Manager) verify(ctx context.Context, m Manifest, key string) error {
	headers := make(http.Header)
	for name, value := range m.Headers {
		headers.Set(name, value)
	}
	if m.Probe.ListKeyHeader == "" || m.Probe.ListKeyHeader == "Authorization" {
		headers.Set("Authorization", "Bearer "+key)
	} else {
		headers.Set(m.Probe.ListKeyHeader, key)
	}
	if _, err := fetch(ctx, p.transport, m.Probe.List, m.Origins, headers); err != nil {
		return fmt.Errorf("list provider models: %w", err)
	}
	index := make(map[string]Model, len(m.Models))
	for _, model := range m.Models {
		index[model.ID] = model
	}
	for _, id := range m.Probe.Generate {
		if err := p.generate(ctx, probeTarget(m, index[id], key)); err != nil {
			return fmt.Errorf("verify generation for %q: %w", id, err)
		}
	}
	return nil
}

func probeTarget(m Manifest, model Model, key string) ProbeModel {
	api, endpoint := model.API, model.BaseURL
	if api == "" {
		api = m.API
	}
	if endpoint == "" {
		endpoint = m.BaseURL
	}
	headers := make(map[string]string, len(m.Headers)+len(model.Headers))
	for name, value := range m.Headers {
		headers[http.CanonicalHeaderKey(name)] = value
	}
	for name, value := range model.Headers {
		headers[http.CanonicalHeaderKey(name)] = value
	}
	return ProbeModel{m.ID, api, endpoint, slices.Clone(m.Origins), model, key, headers, m.Compat, m.AuthHeader}
}
