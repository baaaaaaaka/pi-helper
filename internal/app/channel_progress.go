package app

import (
	"net/http"
	"sync/atomic"
	"time"
)

type channelProgress struct {
	base                http.RoundTripper
	now                 func() time.Time
	lastRead, lastWrite atomic.Int64
}

func (p *channelProgress) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := p.base.RoundTrip(req)
	if err == nil && req.URL.Hostname() == "graph.microsoft.com" && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		at := p.now().UnixMilli()
		switch req.Method {
		case http.MethodGet, http.MethodHead:
			p.lastRead.Store(at)
		default:
			p.lastWrite.Store(at)
		}
	}
	return resp, err
}

func observedAt(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}
