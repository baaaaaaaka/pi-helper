package asr

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/assets"
)

const (
	assetCount    = 4
	maxAssetBytes = 16 << 30
)

type paths struct {
	server, model, mmproj, ffmpeg, modelID string
	refs                                   []*assets.Reference
}

func (p *paths) close() error {
	if p == nil {
		return nil
	}
	var err error
	for _, ref := range p.refs {
		err = errors.Join(err, ref.Close())
	}
	p.refs = nil
	return err
}

type assetJob struct {
	pin                    Asset
	target                 *string
	executable, versionArg string
}

func (m *Managed) install(ctx context.Context, run *setupRun, touch func()) (_ *paths, err error) {
	c := m.cfg
	if err := reapOrphans(c.CacheDir, c.Hostname); err != nil {
		return nil, newError(KindCache, "read ASR server records", err, "")
	}
	if err := m.cleanTemp(); err != nil {
		return nil, newError(KindCache, "clean ASR temp directory", err, "")
	}
	p := &paths{server: c.ServerPath, model: c.ModelPath, mmproj: c.MMProjPath, ffmpeg: c.FFmpegPath}
	mf, err := m.manifest(p)
	if err != nil {
		return nil, err
	}
	p.modelID = mf.ModelID
	defer func() {
		if err != nil {
			m.logCleanup(p.close())
		}
	}()
	jobs := m.assetJobs(p, mf)
	if len(jobs) > 0 {
		if err := os.MkdirAll(m.cfg.CacheDir, 0700); err != nil {
			return nil, newError(KindCache, "create cache dir", err, m.cfg.CacheDir)
		}
	}
	client := &setupClient{cfg: c, run: run, touch: touch}
	for _, job := range jobs {
		client.remaining += job.pin.Size
	}
	for _, job := range jobs {
		if err := p.acquire(ctx, client, job); err != nil {
			return nil, err
		}
		client.remaining -= job.pin.Size
		touch()
	}
	if p.ffmpeg == "" {
		p.ffmpeg, err = systemFFmpeg(ctx)
		if err != nil {
			return nil, err
		}
	}
	for _, name := range []string{p.server, p.model, p.mmproj, p.ffmpeg} {
		if _, err := os.Stat(name); err != nil {
			return nil, newError(KindNotConfigured, "check configured path", err, "")
		}
	}
	return p, nil
}

func (m *Managed) manifest(p *paths) (Manifest, error) {
	if m.cfg.Manifest != nil {
		return *m.cfg.Manifest, nil
	}
	if p.server != "" && p.model != "" && p.mmproj != "" && p.ffmpeg != "" {
		return Manifest{}, nil
	}
	return DefaultManifest(runtime.GOOS, runtime.GOARCH)
}

// Probe the small binaries before downloading the large model files.
func (m *Managed) assetJobs(p *paths, mf Manifest) []assetJob {
	jobs := make([]assetJob, 0, assetCount)
	if p.server == "" {
		jobs = append(jobs, assetJob{mf.Runtime, &p.server, "llama-server", "--version"})
	}
	if p.ffmpeg == "" && mf.FFmpeg.URL != "" {
		jobs = append(jobs, assetJob{mf.FFmpeg, &p.ffmpeg, "ffmpeg", "-version"})
	}
	if p.mmproj == "" {
		jobs = append(jobs, assetJob{pin: mf.MMProj, target: &p.mmproj})
	}
	if p.model == "" {
		jobs = append(jobs, assetJob{pin: mf.Model, target: &p.model})
	}
	return jobs
}

func (p *paths) acquire(ctx context.Context, client *setupClient, job assetJob) error {
	pin := job.pin.managed()
	root, err := assetRoot(client.cfg.CacheDir, pin)
	if err != nil {
		return newError(KindUnsupported, "install "+job.pin.Name, err, "")
	}
	manager := assets.New(root, client)
	before := client.requests
	ref, err := manager.Acquire(ctx, pin)
	if assets.KindOf(err) == assets.Checksum && client.requests == before {
		// A checksum failure before any HTTP request can come from the
		// published payload. This manager owns only that content ID.
		if err := manager.Collect(nil); err != nil {
			return assetError(job.pin.Name, err)
		}
		ref, err = manager.Acquire(ctx, pin)
	}
	if err != nil {
		return assetError(job.pin.Name, err)
	}
	p.refs = append(p.refs, ref)
	path := ref.Path
	if job.executable != "" {
		path = filepath.Join(path, exeName(job.executable))
		if err := validateBinary(ctx, path, job.executable, job.versionArg); err != nil {
			return err
		}
	}
	*job.target = path
	return nil
}

func (a Asset) managed() assets.Asset {
	return assets.Asset{URL: a.URL, Mirrors: a.Mirrors, SHA256: a.SHA256, Size: a.Size, Format: assets.Format(a.Format)}
}

func assetRoot(cache string, pin assets.Asset) (string, error) {
	if len(pin.SHA256) != 64 || pin.Size <= 0 || pin.Size > maxAssetBytes ||
		(pin.Format != assets.FormatFile && pin.Format != assets.FormatTarGz) {
		return "", errors.New("invalid ASR asset pin")
	}
	if _, err := hex.DecodeString(pin.SHA256); err != nil {
		return "", err
	}
	return filepath.Join(cache, "assets", pin.ID()), nil
}

func assetError(name string, err error) error {
	var ae *Error
	if errors.As(err, &ae) {
		return ae
	}
	kind := KindBackend
	switch assets.KindOf(err) {
	case assets.Network:
		kind = KindDownload
	case assets.Checksum:
		kind = KindIntegrity
	case assets.Disk:
		kind = KindCache
		if errors.Is(err, syscall.ENOSPC) {
			kind = KindDiskSpace
		}
	case assets.Unsupported:
		kind = KindUnsupported
	}
	return newError(kind, "install "+name, err, "")
}

func validateBinary(ctx context.Context, path, name, arg string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.Command(path, arg)
	cmd.Env = childEnv()
	_, stderr, err := run(ctx, cmd)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctxError(ctx, "check "+name)
	}
	return classifyRun("check "+name, err, stderr, KindCache)
}

// systemFFmpeg finds an ffmpeg on PATH that has the filters we use.
func systemFFmpeg(ctx context.Context) (string, error) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", newError(KindUnsupported, "find ffmpeg", err, "no managed ffmpeg for this platform; install ffmpeg on PATH")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.Command(path, "-hide_banner", "-filters")
	cmd.Env = childEnv()
	out, stderr, err := run(ctx, cmd)
	if err != nil {
		return "", classifyRun("check system ffmpeg", err, stderr, KindUnsupported)
	}
	if !strings.Contains(out, "atempo") || !strings.Contains(out, "aresample") {
		return "", newError(KindUnsupported, "check system ffmpeg", nil, path+" lacks the atempo/aresample filters")
	}
	return path, nil
}

// setupClient lets M13 own download and retry policy while ASR reports the
// first actual fetch and bounds each attempt by time without progress.
type setupClient struct {
	cfg       ManagedConfig
	run       *setupRun
	touch     func()
	requests  int
	remaining int64
	spaceErr  error
}

func (c *setupClient) Do(req *http.Request) (*http.Response, error) {
	if c.requests == 0 {
		c.spaceErr = checkSpace(c.cfg.CacheDir, c.remaining)
		if c.spaceErr == nil {
			c.run.bytes = c.remaining
			if offset, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(req.Header.Get("Range"), "bytes="), "-"), 10, 64); err == nil {
				c.run.bytes -= offset
			}
			close(c.run.preparing)
		}
	}
	c.requests++
	if c.spaceErr != nil {
		return nil, c.spaceErr
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	idle := c.cfg.inactivity(c.cfg.StallTimeout, func() { cancel(errDownloadStalled) })
	req = req.Clone(ctx)
	req.Header.Set("User-Agent", "pi-helper-asr")
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		idle.stop()
		defer cancel(nil)
		if cause := context.Cause(ctx); cause != nil {
			return nil, cause
		}
		// Redirect targets can carry signed query parameters.
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			err = requestErr.Err
		}
		return nil, err
	}
	resp.Body = &setupBody{ReadCloser: resp.Body, idle: idle, cancel: cancel, touch: c.touch}
	return resp, nil
}

func checkSpace(cache string, remaining int64) error {
	const headroom = 512 << 20
	need := uint64(max(remaining, 0))*2 + headroom
	if free, err := freeBytes(cache); err == nil && free < need {
		return newError(KindDiskSpace, "check free space", nil,
			fmt.Sprintf("%s has %d MiB free, setup needs %d MiB", cache, free>>20, need>>20))
	}
	return nil
}

type setupBody struct {
	io.ReadCloser
	idle   *inactivityTimer
	cancel context.CancelCauseFunc
	touch  func()
}

func (b *setupBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.idle.touch()
		b.touch()
	}
	return n, err
}

func (b *setupBody) Close() error {
	b.idle.stop()
	b.cancel(nil)
	return b.ReadCloser.Close()
}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// Only ASR work files are here. M13 manages the download and staging files.
func (m *Managed) cleanTemp() (err error) {
	const maxTempEntries = 4096
	const staleTempAge = 24 * time.Hour
	f, err := os.Open(m.tmp())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	entries, err := f.ReadDir(maxTempEntries)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	cutoff := m.cfg.now().Add(-staleTempAge)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "req-") && !strings.HasPrefix(name, "key-") {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			if err := os.RemoveAll(filepath.Join(m.tmp(), name)); err != nil {
				return err
			}
		}
	}
	return nil
}
