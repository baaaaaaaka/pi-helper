package hostctl_test

import (
	"context"
	"errors"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/baaaaaaaka/pi-helper/internal/local/hostctl"
)

type terminal struct {
	once sync.Once
	done chan struct{}
}

func (t *terminal) Close() error          { t.once.Do(func() { close(t.done) }); return nil }
func (t *terminal) Done() <-chan struct{} { return t.done }
func (t *terminal) Relay(context.Context, attach.Console, <-chan struct{}) (attach.Reason, error) {
	return attach.Detached, nil
}

type host struct {
	done       chan struct{}
	terminal   *terminal
	activity   hostctl.Activity
	deliveries int
	onDeliver  func()
	onStop     func() error
	stops      int
	exitErr    error
}

func (h *host) Attach(context.Context, attach.Size) (hostctl.Terminal, error) {
	if h.terminal != nil {
		if err := h.terminal.Close(); err != nil {
			return nil, err
		}
	}
	h.terminal = &terminal{done: make(chan struct{})}
	return h.terminal, nil
}

func (h *host) Deliver(context.Context, hostctl.Delivery) error {
	h.deliveries++
	if h.onDeliver != nil {
		h.onDeliver()
	}
	return nil
}
func (h *host) Activity() hostctl.Activity { return h.activity }
func (h *host) Done() <-chan struct{}      { return h.done }
func (h *host) Err() error                 { return h.exitErr }

func (h *host) StopIfIdle(_ context.Context, expected hostctl.Activity) error {
	if h.onStop != nil {
		return h.onStop()
	}
	if h.activity != expected || h.activity.PendingInput || h.activity.Question || h.activity.Shell || h.activity.Running {
		return hostctl.ErrInUse
	}
	h.stops++
	close(h.done)
	return nil
}

type fixture struct {
	clock   time.Time
	hosts   map[string]*host
	pool    *hostctl.Controller
	crashes chan hostctl.Crash
}

func newFixture(t testing.TB, slots int) *fixture {
	t.Helper()
	f := &fixture{clock: time.Unix(1_000_000, 0), hosts: make(map[string]*host), crashes: make(chan hostctl.Crash, 1)}
	pool, err := hostctl.New(hostctl.Config{
		MaxHosts: slots + 1, MemoryBudget: int64(slots) * 100, PeakRSS: 100,
		Now: func() time.Time { return f.clock },
		Start: func(_ context.Context, req hostctl.Reservation) (hostctl.Host, error) {
			key := req.Session.Path
			h := &host{done: make(chan struct{})}
			f.hosts[key] = h
			return h, nil
		},
		ReportCrash: func(crash hostctl.Crash) { f.crashes <- crash },
	})
	if err != nil {
		t.Fatal(err)
	}
	f.pool = pool
	return f
}

func (f *fixture) deliver(t testing.TB, key string) {
	t.Helper()
	if err := f.pool.Deliver(context.Background(), key, hostctl.Delivery{InputID: "k", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) reap(t testing.TB, expected int) {
	t.Helper()
	if n, err := f.pool.Reap(context.Background()); err != nil || n != expected {
		t.Fatalf("reap = %d, %v, want %d", n, err, expected)
	}
}

// Adapted from cxp internal/core/codex TestPoolWarmReapAndPIDFile.
func TestPoolWarmReap(t *testing.T) {
	f := newFixture(t, 1)
	f.deliver(t, "conv-1")
	first := f.hosts["conv-1"]
	f.deliver(t, "conv-1")
	if f.hosts["conv-1"] != first {
		t.Fatal("second delivery replaced warm host")
	}
	f.reap(t, 0)
	f.clock = f.clock.Add(5 * time.Minute)
	f.reap(t, 1)
	if first.stops != 1 || f.pool.Used() != 0 {
		t.Fatal("reap did not release slot")
	}
	f.deliver(t, "conv-1")
	if f.hosts["conv-1"] == first || f.hosts["conv-1"].deliveries != 1 {
		t.Fatal("delivery did not reach restarted host")
	}
}

func TestSlotPressureSkipsShellAfterDisconnect(t *testing.T) {
	f := newFixture(t, 2)
	ctx := context.Background()
	window, err := f.pool.Attach(ctx, "shell", attach.Size{Columns: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	shell := f.hosts["shell"]
	shell.activity.Shell = true
	if err := window.Close(); err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(time.Minute)
	f.deliver(t, "oldest")
	f.deliver(t, "incoming")
	if shell.stops != 0 || f.hosts["oldest"].stops != 1 {
		t.Fatal("wrong victim under pressure")
	}
	f.hosts["incoming"].activity.Question = true
	f.clock = f.clock.Add(5 * time.Minute)
	f.reap(t, 0)
	if err := f.pool.Deliver(ctx, "full", hostctl.Delivery{}); !errors.Is(err, hostctl.ErrCapacity) {
		t.Fatalf("full admission = %v", err)
	}
	shell.activity = hostctl.Activity{LastUsed: f.clock}
	f.deliver(t, "shell")
	if f.hosts["shell"] != shell || shell.deliveries != 1 {
		t.Fatal("running shell host was replaced")
	}
	f.clock = f.clock.Add(5 * time.Minute)
	f.reap(t, 1)
}

func TestCrashReleasesSlot(t *testing.T) {
	f := newFixture(t, 1)
	f.deliver(t, "a")
	h := f.hosts["a"]
	h.exitErr = errors.New("child failed")
	close(h.done)
	if crash := <-f.crashes; crash.Key != "a" || !errors.Is(crash.Err, h.exitErr) {
		t.Fatalf("crash = %+v", crash)
	}
	f.deliver(t, "b")
}

func TestReservationsDuringStart(t *testing.T) {
	started, unblock := make(chan struct{}), make(chan struct{})
	ctx := context.Background()
	p, err := hostctl.New(hostctl.Config{
		MaxHosts: 1, MemoryBudget: 10, PeakRSS: 10, Now: func() time.Time { return time.Unix(1, 0) },
		Start: func(context.Context, hostctl.Reservation) (hostctl.Host, error) {
			close(started)
			<-unblock
			return nil, context.Canceled
		},
		ReportCrash: func(hostctl.Crash) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Deliver(ctx, "a", hostctl.Delivery{}) }()
	<-started
	second := p.Deliver(ctx, "b", hostctl.Delivery{})
	close(unblock)
	if !errors.Is(second, hostctl.ErrCapacity) {
		t.Errorf("second start: %v", second)
	}
	if err := <-done; !errors.Is(err, context.Canceled) || p.Used() != 0 {
		t.Fatalf("failed start leaked a slot: %v", err)
	}
}

func TestPoolModel(t *testing.T) {
	f := newFixture(t, 3)
	last := map[string]time.Time{}
	rng := rand.New(rand.NewSource(119))
	keys := []string{"a", "b", "c", "d", "e"}
	for step := 0; step < 300; step++ {
		f.clock = f.clock.Add(time.Duration(1+rng.Intn(150)) * time.Second)
		if rng.Intn(3) == 0 {
			expired := 0
			for key, seen := range last {
				if f.clock.Sub(seen) < 5*time.Minute {
					continue
				}
				delete(last, key)
				expired++
			}
			f.reap(t, expired)
		} else {
			key := keys[rng.Intn(len(keys))]
			if _, ok := last[key]; !ok && len(last) == 3 {
				delete(last, oldest(last))
			}
			f.deliver(t, key)
			last[key] = f.clock
		}
		assertModel(t, f, last)
	}
}

func oldest(last map[string]time.Time) string {
	var oldestKey string
	for key, at := range last {
		if oldestKey == "" || at.Before(last[oldestKey]) {
			oldestKey = key
		}
	}
	return oldestKey
}

func assertModel(t *testing.T, f *fixture, last map[string]time.Time) {
	t.Helper()
	if f.pool.Used() != len(last) {
		t.Fatalf("active slots: %d, want %d", f.pool.Used(), len(last))
	}
	for key, h := range f.hosts {
		_, live := last[key]
		if live != (h.stops == 0) {
			t.Fatalf("%s: stop count %d, want live %v", key, h.stops, live)
		}
	}
}

func BenchmarkReap50WarmHosts(b *testing.B) {
	f := newFixture(b, 50)
	for i := 0; i < 50; i++ {
		f.deliver(b, string(rune('A'+i)))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.reap(b, 0)
	}
}

func TestReapSkipsDeliveryInFlight(t *testing.T) {
	f := newFixture(t, 1)
	f.deliver(t, "a")
	f.clock = f.clock.Add(hostctl.IdleTimeout)
	started, finish := make(chan struct{}), make(chan struct{})
	h := f.hosts["a"]
	h.onDeliver = func() { close(started); <-finish }
	result := make(chan error, 1)
	go func() { result <- f.pool.Deliver(t.Context(), "a", hostctl.Delivery{}) }()
	<-started
	f.reap(t, 0)
	close(finish)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(hostctl.IdleTimeout)
	f.reap(t, 1)
}

func TestReclaimWithoutExitKeepsSlot(t *testing.T) {
	f := newFixture(t, 1)
	f.deliver(t, "old")
	h := f.hosts["old"]
	h.onStop = func() error { return nil }
	f.clock = f.clock.Add(hostctl.IdleTimeout)
	n, err := f.pool.Reap(t.Context())
	if err == nil || n != 0 || f.pool.Used() != 1 {
		t.Fatalf("unconfirmed exit: reaped %d, used %d, err %v", n, f.pool.Used(), err)
	}
	h.onStop = nil
	f.reap(t, 1)
}
