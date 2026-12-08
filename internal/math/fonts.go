package math

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
)

const maxFontAssets = 16

type fontSource struct {
	assets  *assets.Manager
	policy  acquisitionPolicy
	entries map[string]*fontEntry
}

type fontEntry struct {
	pin      assets.Asset
	download acquisition[*assets.Reference]
}

func newFontSource(manager *assets.Manager, fonts []teams.FontAsset, p acquisitionPolicy) (*fontSource, error) {
	s := &fontSource{assets: manager, policy: p, entries: make(map[string]*fontEntry, len(fonts))}
	for _, font := range fonts {
		if _, exists := s.entries[font.URL]; exists {
			return nil, fmt.Errorf("math: duplicate URL for font %s", font.ID)
		}
		s.entries[font.URL] = &fontEntry{pin: assets.Asset{
			URL: font.URL, SHA256: font.SHA256, Size: font.Size, Format: assets.FormatFile,
		}}
	}
	return s, nil
}

func (s *fontSource) client() *http.Client { return &http.Client{Transport: s} }

// The Teams renderer still checks cmap and uses the original font filename
// and license. Its HTTP client can only read an asset M13 has already verified.
func (s *fontSource) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	entry, ok := s.entries[req.URL.String()]
	if req.Method != http.MethodGet || !ok {
		return nil, errors.New("math: unexpected font request")
	}
	ref, err := entry.download.get(s.policy, func(ctx context.Context) (*assets.Reference, error) {
		return s.assets.Acquire(ctx, entry.pin)
	})
	if err != nil {
		return nil, err
	}
	file, err := os.Open(ref.Path)
	if err != nil {
		return nil, fmt.Errorf("math: open font asset: %w", err)
	}
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK",
		Header: make(http.Header), Body: file, ContentLength: entry.pin.Size,
	}, nil
}

func (s *fontSource) close() error {
	var err error
	for _, entry := range s.entries {
		err = errors.Join(err, entry.download.close())
	}
	return err
}
