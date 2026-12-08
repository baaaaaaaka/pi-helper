package perf

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

type graphLimiter struct {
	plan                graphPlan
	inner               http.RoundTripper
	mu                  sync.Mutex
	nextRead, nextWrite time.Time
	nextChat            map[string]time.Time
	attempts, success   atomic.Int64
}

func newGraphLimiter(plan graphPlan) *graphLimiter {
	direct := http.DefaultTransport.(*http.Transport).Clone()
	direct.Proxy = nil
	return &graphLimiter{plan: plan, inner: direct, nextChat: make(map[string]time.Time)}
}

func (l *graphLimiter) reserve(method, chat string, now time.Time) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	if method == http.MethodGet {
		at := maxTime(now, l.nextRead)
		l.nextRead = at.Add(time.Second / time.Duration(l.plan.AccountReadsPerSecond))
		return at
	}

	at := maxTime(now, l.nextWrite)
	if chat != "" {
		at = maxTime(at, l.nextChat[chat])
		l.nextChat[chat] = at.Add(time.Second / time.Duration(l.plan.ChatWritesPerSecond))
	}
	l.nextWrite = at.Add(time.Second / time.Duration(l.plan.AccountWritesPerSecond))
	return at
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (l *graphLimiter) RoundTrip(req *http.Request) (*http.Response, error) {
	_, path, _ := strings.Cut(req.URL.Path, "/chats/")
	chat, resource, _ := strings.Cut(path, "/")
	fixture := req.Method == http.MethodPost && strings.HasPrefix(chat, "graph-") && resource == "messages"
	wait := time.NewTimer(time.Until(l.reserve(req.Method, chat, time.Now())))
	defer wait.Stop()
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-wait.C:
	}
	if fixture {
		if attempt := l.attempts.Add(1); attempt%graphFaultEvery == 0 {
			index := (attempt/graphFaultEvery - 1) % int64(len(l.plan.Faults))
			return limitResponse(l.plan.Faults[index]), nil
		}
	}
	resp, err := l.inner.RoundTrip(req)
	if fixture && err == nil && resp.StatusCode == http.StatusCreated {
		l.success.Add(1)
	}
	return resp, err
}

func limitResponse(fault graphFault) *http.Response {
	header := make(http.Header)
	header.Set("Retry-After", strconv.Itoa(fault.RetryAfterSeconds))
	header.Set("X-MS-Throttle-Scope", fault.Scope)
	return &http.Response{
		StatusCode: fault.Status, Header: header,
		Body: io.NopCloser(strings.NewReader("{\"error\":{\"code\":\"TooManyRequests\"}}")),
	}
}

func drainGraph(t *testing.T, st *store.Store, adapter channel.Channel, limiter *graphLimiter, expected int, budget time.Duration) time.Duration {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), budget)
	defer cancel()
	start := time.Now()
	_, stop := startSender(t, ctx, st, adapter, engine.ProductionTiming())
	ticker := time.NewTicker(engineProbeInterval)
	defer ticker.Stop()
	for range budget/engineProbeInterval + 1 {
		counts, err := st.OutboxCounts()
		check(t, err)
		if limiter.success.Load() == int64(expected) && counts[store.OutQueued]+counts[store.OutSending]+counts[store.OutUnknown] == 0 {
			elapsed := time.Since(start)
			stop()
			if elapsed > budget {
				t.Errorf("B-THR-1 elapsed %s, limit %s", elapsed, budget)
			}
			return elapsed
		}
		select {
		case <-ctx.Done():
			t.Fatal(fmt.Errorf("B-THR-1 sent %d/%d in %s (limit %s), remaining %v", limiter.success.Load(), expected, time.Since(start), budget, counts))
		case <-ticker.C:
		}
	}
	t.Fatalf("B-THR-1 timed out with %d/%d writes", limiter.success.Load(), expected)
	return 0
}
