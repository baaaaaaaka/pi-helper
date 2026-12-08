package localproxy

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

func (p *HTTPProxy) serveHealth(w http.ResponseWriter, r *http.Request) {
	status := http.StatusOK
	ok := true
	var healthErr string
	if p.health != nil {
		err := p.probeHealth(r.Context())
		if err != nil {
			status = http.StatusServiceUnavailable
			ok = false
			healthErr = err.Error()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	details := HealthStatus{Alive: true, TunnelReady: ok}
	if p.details != nil {
		extra := p.details(r.Context())
		details = extra
		details.Alive = true
		details.TunnelReady = ok
	}
	if probes := p.probeCount.Load(); probes > details.ProbeCount {
		details.ProbeCount = probes
	}
	if failures := p.backendFailures.Load(); failures > details.BackendFailures {
		details.BackendFailures = failures
	}
	_ = json.NewEncoder(w).Encode(struct {
		OK         bool   `json:"ok"`
		InstanceID string `json:"instanceId"`
		Error      string `json:"error"`
		HealthStatus
	}{
		OK:           ok,
		InstanceID:   p.instanceID,
		Error:        healthErr,
		HealthStatus: details,
	})
}

// probeHealth runs at most one backend health probe for a TTL window. Every
// caller still gets its own context cancellation semantics while the actual
// probe is bounded by the proxy's internal timeout and is shared by all
// waiters.
func (p *HTTPProxy) probeHealth(ctx context.Context) error {
	if p == nil || p.health == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		p.healthMu.Lock()
		now := time.Now()
		if p.healthCached && now.Sub(p.healthCachedAt) <= p.healthTTL {
			err := p.healthCachedError
			p.healthMu.Unlock()
			return err
		}
		if inFlight := p.healthInFlight; inFlight != nil {
			p.healthMu.Unlock()
			select {
			case <-inFlight:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		inFlight := make(chan struct{})
		p.healthInFlight = inFlight
		p.probeCount.Add(1)
		p.healthMu.Unlock()

		go p.completeHealthProbe(inFlight)
		select {
		case <-inFlight:
			p.healthMu.Lock()
			err := p.healthCachedError
			p.healthMu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (p *HTTPProxy) completeHealthProbe(inFlight chan struct{}) {
	probeCtx, cancel := context.WithTimeout(context.Background(), p.healthTimeout)
	err := p.health(probeCtx)
	cancel()

	p.healthMu.Lock()
	p.healthCached = true
	p.healthCachedAt = time.Now()
	p.healthCachedError = err
	p.healthInFlight = nil
	close(inFlight)
	p.healthMu.Unlock()
}
