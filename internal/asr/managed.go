package asr

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type processLifetime uint8

const (
	terminateWithOwner processLifetime = iota
	allowOrphan
)

type timer interface {
	Stop() bool
	Reset(time.Duration) bool
}

// ManagedConfig configures the managed llama.cpp backend.
type ManagedConfig struct {
	CacheDir string
	Device   string
	Manifest *Manifest
	Logf     func(string, ...any)
	Hostname string

	ServerPath, ModelPath, MMProjPath, FFmpegPath         string
	SetupTimeout, SetupIdleTimeout, IntegrityBackoff      time.Duration
	RequestTimeout, LoadTimeout, IdleUnload, StallTimeout time.Duration
	Speed                                                 float64
	SegmentSeconds                                        int
	HTTPClient                                            *http.Client

	key       func() string
	lifetime  processLifetime
	now       func() time.Time
	afterFunc func(time.Duration, func()) timer
}

// Server sizing that keeps memory at about 1.4 GB (Q8_0 0.6B model +
// projector + a 2048-token context, one slot) and CPU at MaxThreads.
const (
	contextTokens = 2048
	maxTokens     = 1024
	stickyFor     = time.Hour // native-load / unsupported failures are not retried sooner
	transcribeMsg = "Transcribe the audio exactly. Do not translate. Preserve the spoken language. Preserve English words, acronyms, code identifiers, file names, and paths as spoken."
)

// Managed is safe for concurrent use and runs one transcription at a time.
type Managed struct {
	cfg      ManagedConfig
	closeCtx context.Context
	closeFn  context.CancelFunc

	mu             sync.Mutex
	setup          *setupRun
	ready          *paths
	failErr        error
	failUntil      time.Time
	integrityFails int
	setupFailures  map[string]error
	phase          setupPhase

	runMu   sync.Mutex
	srv     *llamaServer
	lastUse time.Time
	idle    timer
}

func NewManaged(cfg ManagedConfig) *Managed {
	if cfg.CacheDir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			base = os.TempDir()
		}
		cfg.CacheDir = filepath.Join(base, "pi-helper", "asr")
	}
	if abs, err := filepath.Abs(cfg.CacheDir); err == nil {
		cfg.CacheDir = abs
	}
	cfg.defaults()
	if cfg.Hostname == "" {
		cfg.Hostname = hostName()
	}
	m := &Managed{cfg: cfg, setupFailures: make(map[string]error)}
	m.closeCtx, m.closeFn = context.WithCancel(context.Background())
	if err := reapOrphans(cfg.CacheDir, cfg.Hostname); err != nil {
		m.logCleanup(newError(KindCache, "read ASR server records", err, ""))
	}
	return m
}

func (c *ManagedConfig) defaults() {
	setDefault(&c.SetupTimeout, 30*time.Minute)
	setDefault(&c.SetupIdleTimeout, 10*time.Minute)
	setDefault(&c.IntegrityBackoff, time.Minute)
	setDefault(&c.RequestTimeout, 15*time.Minute)
	setDefault(&c.LoadTimeout, 5*time.Minute)
	setDefault(&c.IdleUnload, 30*time.Minute)
	setDefault(&c.StallTimeout, time.Minute)
	if c.Speed <= 0 {
		c.Speed = 1.25
	}
	if c.SegmentSeconds <= 0 {
		c.SegmentSeconds = 60
	}
	c.SegmentSeconds = min(c.SegmentSeconds, 60)
	if c.now == nil {
		c.now = time.Now
	}
	if c.afterFunc == nil {
		c.afterFunc = func(delay time.Duration, fn func()) timer { return time.AfterFunc(delay, fn) }
	}
	if c.key == nil {
		c.key = rand.Text
	}
	if c.HTTPClient == nil {
		c.HTTPClient = &http.Client{}
	}
}

// New picks the backend: the external command when one is configured,
// otherwise the managed runtime.
func New(command string, args []string, cfg ManagedConfig) Transcriber {
	if c := NewCommand(command, args); c != nil {
		return c
	}
	return NewManaged(cfg)
}

func setDefault(d *time.Duration, v time.Duration) {
	if *d <= 0 {
		*d = v
	}
}

// Close cancels setup, stops the server and releases all acquired assets.
func (m *Managed) Close() error {
	m.mu.Lock()
	m.transitionLocked(setupClosed)
	active := m.setup
	m.mu.Unlock()
	m.closeFn()
	if active != nil {
		<-active.done
	}
	m.runMu.Lock()
	defer m.runMu.Unlock()
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	m.mu.Lock()
	ready := m.ready
	m.ready = nil
	m.mu.Unlock()
	return errors.Join(m.stopServerLocked(), ready.close())
}

func (m *Managed) Transcribe(ctx context.Context, req Request) (Result, error) {
	if info, err := os.Stat(req.Path); err != nil || !info.Mode().IsRegular() {
		return Result{}, newError(KindMedia, "open voice file", err, req.Path)
	}
	_, err := m.waitReady(ctx, req)
	if err != nil {
		return Result{}, err
	}
	return m.transcribeOnce(ctx, req)
}

func (m *Managed) transcribeOnce(ctx context.Context, req Request) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, m.cfg.RequestTimeout)
	defer cancel()
	stop := context.AfterFunc(m.closeCtx, cancel)
	defer stop()
	m.runMu.Lock()
	defer m.runMu.Unlock()
	if m.closeCtx.Err() != nil {
		return Result{}, newError(KindCanceled, "transcribe", m.closeCtx.Err(), "")
	}
	m.mu.Lock()
	p, failure := m.ready, m.failErr
	m.mu.Unlock()
	if p == nil {
		if failure == nil {
			failure = newError(KindPreparing, "prepare voice recognition", nil, "")
		}
		return Result{}, failure
	}
	if ctx.Err() != nil {
		return Result{}, ctxError(ctx, "transcribe")
	}
	res, err := m.transcribeLocked(ctx, p, req)
	m.lastUse = m.cfg.now()
	m.armIdleLocked()
	if err != nil && ctx.Err() != nil {
		err = ctxError(ctx, "transcribe")
	}
	if KindOf(err) == KindNativeLoad || KindOf(err) == KindIntegrity {
		m.stick(err, p)
	}
	return res, err
}

func (m *Managed) stick(err error, p *paths) {
	m.mu.Lock()
	m.recordFailureLocked(err)
	m.ready = nil
	if m.phase != setupClosed {
		m.transitionLocked(setupCold)
	}
	m.mu.Unlock()
	m.logCleanup(errors.Join(m.stopServerLocked(), p.close()))
}

func (m *Managed) device() string {
	if runtime.GOOS == "linux" {
		return "cpu"
	}
	switch strings.ToLower(strings.TrimSpace(m.cfg.Device)) {
	case "", "cpu", "none":
		return "cpu"
	default:
		return "gpu"
	}
}

func (m *Managed) tmp() string { return filepath.Join(m.cfg.CacheDir, "tmp") }

func (m *Managed) logCleanup(err error) {
	if err != nil && m.cfg.Logf != nil {
		m.cfg.Logf("ASR cleanup: %v", err)
	}
}

func (m *Managed) startServerLocked(ctx context.Context, p *paths) error {
	if m.srv != nil && m.srv.phase == serverActive && m.srv.alive() {
		return nil
	}
	if err := m.stopServerLocked(); err != nil {
		return newError(KindBackend, "stop llama-server", err, "")
	}
	srv, err := startLlamaServer(ctx, p, m.device(), m.cfg)
	m.srv = srv
	return err
}

func (m *Managed) stopServerLocked() error {
	if m.srv == nil {
		return nil
	}
	err := m.srv.stop()
	if !m.srv.alive() && !errors.Is(err, errServerStopping) {
		m.srv = nil
	}
	return err
}

func (m *Managed) armIdleLocked() {
	if m.srv == nil {
		return
	}
	if m.idle != nil {
		m.idle.Stop()
	}
	m.idle = m.cfg.afterFunc(m.cfg.IdleUnload, m.unloadIdle)
}

func (m *Managed) unloadIdle() {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	if m.cfg.now().Sub(m.lastUse) >= m.cfg.IdleUnload {
		m.logCleanup(m.stopServerLocked())
	}
}
