// Package math connects the Teams formula renderer to pih-managed assets.
package math

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
	"github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/update/pi"
)

const fontCacheTimeout = 50 * time.Millisecond

type Config struct {
	// Assets uses the same proxy-configured HTTP client as other pih assets.
	Assets *assets.Manager
	// Node configures pih's Node version policy. New supplies its Assets field.
	Node       pi.NodeResolver
	Dir        string
	Npm        string
	Env        []string
	LogFailure func(string)
	// Fonts defaults to the Teams pins. An empty slice disables font acquisition.
	Fonts        []teams.FontAsset
	AssetTimeout time.Duration
	Now          func() time.Time
}

type Renderer struct {
	mu         sync.RWMutex
	policy     acquisitionPolicy
	cancel     context.CancelFunc
	node       acquisition[*managedRenderer]
	loadNode   func(context.Context) (*managedRenderer, error)
	fonts      *fontSource
	logFailure func(string)
}

type managedRenderer struct {
	runtime  pi.Runtime
	renderer *teams.NodeMath
}

func (m *managedRenderer) Close() error { return m.runtime.Close() }

var _ teams.MathRenderer = (*Renderer)(nil)

// New creates a renderer for teams.Config.Math. Close it at service shutdown.
func New(cfg Config) (*Renderer, error) {
	if cfg.Assets == nil {
		return nil, errors.New("math: asset manager is required")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.AssetTimeout <= 0 {
		cfg.AssetTimeout = defaultAssetTimeout
	}
	if cfg.Fonts == nil {
		cfg.Fonts = teams.DefaultMathFonts
	}
	if len(cfg.Fonts) > maxFontAssets {
		return nil, fmt.Errorf("math: more than %d font assets", maxFontAssets)
	}
	cfg.Fonts = append([]teams.FontAsset{}, cfg.Fonts...)
	cfg.Node.Assets = cfg.Assets
	cfg.Env = append([]string{}, cfg.Env...)
	if cfg.LogFailure == nil {
		cfg.LogFailure = func(string) {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := acquisitionPolicy{ctx: ctx, now: cfg.Now, timeout: cfg.AssetTimeout}
	fonts, err := newFontSource(cfg.Assets, cfg.Fonts, p)
	if err != nil {
		cancel()
		return nil, err
	}
	return &Renderer{
		policy: p, cancel: cancel, fonts: fonts, logFailure: cfg.LogFailure,
		loadNode: func(ctx context.Context) (*managedRenderer, error) {
			return openRenderer(ctx, cfg, fonts)
		},
	}, nil
}

func openRenderer(ctx context.Context, cfg Config, fonts *fontSource) (*managedRenderer, error) {
	runtime, err := cfg.Node.Acquire(ctx)
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			cfg.LogFailure("Teams math Node acquisition")
		}
		return nil, fmt.Errorf("math: acquire Node: %w", err)
	}
	if !filepath.IsAbs(runtime.Node) {
		cfg.LogFailure("Teams math Node path validation")
		err := fmt.Errorf("math: Node executable path %q is not absolute", runtime.Node)
		return nil, errors.Join(err, runtime.Close())
	}
	renderer := &teams.NodeMath{
		Dir: cfg.Dir, Node: runtime.Node, Npm: cfg.Npm, Fonts: cfg.Fonts,
		HTTP: fonts.client(), FontTimeout: fontCacheTimeout, NpmEnv: cfg.Env,
	}
	if renderer.Npm == "" {
		renderer.Npm, renderer.NpmArgs = runtime.Node, []string{runtime.NPM}
	}
	if err := renderer.PrepareRuntime(ctx); err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) {
			cfg.LogFailure("Teams math dependency installation")
		}
		return nil, errors.Join(err, runtime.Close())
	}
	return &managedRenderer{runtime: runtime, renderer: renderer}, nil
}

// Warm starts acquisition before the first formula arrives.
func (r *Renderer) Warm() {
	r.mu.RLock()
	defer r.mu.RUnlock()
	// The acquisition reports failures from the worker that owns it.
	_, _ = r.node.get(r.policy, r.loadNode)
}

func (r *Renderer) Render(ctx context.Context, sources []string) ([]teams.MathResult, error) {
	if len(sources) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, err := r.node.get(r.policy, r.loadNode)
	if err != nil {
		if errors.Is(err, errAssetPending) {
			r.logFailure("Teams math runtime readiness")
		}
		return nil, err
	}
	renderCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(r.policy.ctx, cancel)
	defer stop()
	defer cancel()
	results, err := m.renderer.Render(renderCtx, sources)
	if renderCtx.Err() == nil {
		r.reportBatch(results, err)
	}
	return results, err
}

func (r *Renderer) reportBatch(results []teams.MathResult, err error) {
	if err != nil {
		r.logFailure("Teams math batch rendering")
		return
	}
	for _, result := range results {
		if result.Err != nil {
			r.logFailure("Teams math formula rendering")
			return
		}
	}
}

// Close cancels acquisition and releases assets after current renders stop.
func (r *Renderer) Close() error {
	r.cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	return errors.Join(r.node.close(), r.fonts.close())
}
