package app

import (
	"errors"
	"net/http"
)

type teamsFenceTransport struct {
	base  http.RoundTripper
	fence func() error
}

func teamsFencedHTTPClient(c *http.Client, fence func() error) *http.Client {
	out := *c
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	out.Transport = teamsFenceTransport{base: base, fence: fence}
	return &out
}

func (t teamsFenceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		if err := t.fence(); err != nil {
			if req.Body != nil {
				err = errors.Join(err, req.Body.Close())
			}
			return nil, err
		}
	}
	return t.base.RoundTrip(req)
}
