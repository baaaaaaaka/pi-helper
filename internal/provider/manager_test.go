package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/baaaaaaaka/pi-helper/internal/secrets"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type harness struct {
	p                  *Manager
	manifest           Manifest
	lists, generations int
	code               int
	location           string
}

func newHarness(t testing.TB) *harness {
	t.Helper()
	dir := t.TempDir()
	h := &harness{manifest: fixture(t), code: 200}
	h.p = New(Options{
		ConfigPath: filepath.Join(dir, "config.sqlite"),
		ModelsPath: filepath.Join(dir, "models.json"),
		Secrets:    secrets.New(filepath.Join(dir, "secrets")),
		Fetch:      func(_ context.Context, _ string) ([]byte, error) { return json.Marshal(h.manifest) },
		Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			h.lists++
			if r.URL.Host != "model.example" || r.Header.Get("Authorization") != "Bearer test-key" {
				t.Errorf("unexpected probe %s", r.URL)
			}
			res := &http.Response{StatusCode: h.code, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}
			res.Header.Set("Location", h.location)
			return res, nil
		}),
		Generate: func(_ context.Context, p ProbeModel) error {
			h.generations++
			if p.Key != "test-key" || p.API != "openai-completions" || !strings.HasPrefix(p.BaseURL, "https://model.example/") {
				t.Error("invalid generation probe")
			}
			return nil
		},
	})
	return h
}

func (h *harness) add(t testing.TB) Change {
	t.Helper()
	p, err := h.p.Prepare(context.Background(), "https://fake.example/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	approval := p.Approval()
	if approval.DefaultModel != "fake-chat" || len(approval.Origins) != 1 || len(approval.ProxyModels) != 1 {
		t.Fatalf("bad approval: %+v", approval)
	}
	approval.Origins[0] = "https://changed.example"
	change, err := h.p.Add(context.Background(), p, "test-key")
	if err != nil {
		t.Fatal(err)
	}
	return change
}

func modelsFile(t testing.TB, p *Manager) []byte {
	t.Helper()
	data, err := os.ReadFile(p.modelsPath)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestP115InstallAndSecretGuard(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	if change := h.add(t); !change.ModelsChanged || h.lists != 1 || h.generations != 1 {
		t.Fatalf("add: %+v", change)
	}
	data := modelsFile(t, h.p)
	assertPiOutput(t, data, h.manifest.BaseURL)
	policies, err := h.p.Policies(ctx)
	if err != nil || len(policies) != 1 || policies[0].Origins[0] != h.manifest.Origins[0] {
		t.Fatalf("policies %v %v", policies, err)
	}
	var out bytes.Buffer
	if err := h.p.SecretGet(ctx, []string{"fake-key"}, &out); err != nil || out.String() != "test-key\n" {
		t.Fatalf("secret get: %v", err)
	}
	out.Reset()
	tampered := bytes.ReplaceAll(data, []byte("https://model.example/api"), []byte("https://outside.example/new"))
	if err := os.WriteFile(h.p.modelsPath, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.p.SecretGet(ctx, []string{"fake-key"}, &out); !errors.Is(err, ErrOrigin) || out.Len() != 0 {
		t.Fatalf("tampered file returned credentials: %v", err)
	}
}

func assertPiOutput(t *testing.T, data []byte, baseURL string) {
	t.Helper()
	if !bytes.Contains(data, []byte(`"!pih secret get fake-key"`)) || !bytes.Contains(data, []byte(baseURL)) ||
		bytes.Contains(data, []byte("test-key")) || bytes.Contains(data, []byte("requiresProxy")) {
		t.Fatalf("invalid Pi output: %s", data)
	}
}

func TestSyncRejectsUnapprovedChange(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.add(t)
	data := modelsFile(t, h.p)
	h.manifest.Version = "2"
	h.manifest.Origins = append(h.manifest.Origins, "https://outside.example")
	h.manifest.BaseURL = "https://outside.example/api"
	if _, err := h.p.Sync(ctx, "fake"); !errors.Is(err, ErrOrigin) {
		t.Fatalf("update admitted: %v", err)
	}
	status, err := h.p.Status(ctx, "fake")
	if err != nil || status.Notice == "" || status.Version != "1" || h.lists != 1 || !bytes.Equal(data, modelsFile(t, h.p)) {
		t.Fatalf("out-of-scope update changed state: %+v %v", status, err)
	}
	h.manifest.Origins = h.manifest.Origins[:1]
	h.manifest.BaseURL = "https://model.example/new"
	if change, err := h.p.Sync(ctx, "fake"); err != nil || !change.ModelsChanged || h.generations != 2 {
		t.Fatalf("allowed sync: %+v %v", change, err)
	}
}

func TestModelHintsSurviveInstall(t *testing.T) {
	h := newHarness(t)
	h.add(t)
	hints, err := h.p.ModelHints(t.Context(), "fake")
	if err != nil || hints.DefaultThinkingLevel != Low || hints.DefaultModel != "fake-chat" ||
		!slices.Equal(hints.Recommended, []string{"fake-chat"}) || !slices.Equal(hints.ProxyModels, []string{"fake-chat"}) {
		t.Fatalf("hints: %+v %v", hints, err)
	}
}

func TestProbeRejectsRedirectBeforeGeneration(t *testing.T) {
	for _, target := range []string{"/target", "https://other.example/target"} {
		t.Run(target, func(t *testing.T) {
			h := newHarness(t)
			h.code, h.location = 307, target
			plan, err := h.p.Prepare(context.Background(), "https://fake.example")
			if err != nil {
				t.Fatal(err)
			}
			_, err = h.p.Add(context.Background(), plan, "test-key")
			if err == nil || !strings.Contains(err.Error(), "redirect rejected") || h.lists != 1 || h.generations != 0 {
				t.Fatalf("redirect: %v, counts %d/%d", err, h.lists, h.generations)
			}
			if _, err := os.Stat(h.p.modelsPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("wrote models: %v", err)
			}
		})
	}
}

func BenchmarkSecretGet(b *testing.B) {
	h := newHarness(b)
	h.add(b)
	ctx := context.Background()
	b.ResetTimer()
	b.ReportAllocs()
	for b.Loop() {
		if err := h.p.SecretGet(ctx, []string{"fake-key"}, io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSameProviderSync(b *testing.B) {
	h := newHarness(b)
	h.add(b)
	ctx := context.Background()
	original, err := os.Stat(h.p.modelsPath)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for b.Loop() {
		if change, err := h.p.Sync(ctx, "fake"); err != nil || change.ModelsChanged {
			b.Fatalf("changed: %+v %v", change, err)
		}
	}
	b.StopTimer()
	after, err := os.Stat(h.p.modelsPath)
	if err != nil || !os.SameFile(original, after) || !original.ModTime().Equal(after.ModTime()) || h.lists != 1 {
		b.Fatalf("same sync rewrote or reverified models: %v", err)
	}
}

func TestProviderKeyScopedToConfig(t *testing.T) {
	a, b := newHarness(t), newHarness(t)
	a.add(t)
	b.p.configPath = filepath.Join(filepath.Dir(a.p.configPath), "b.sqlite")
	b.p.keys = a.p.keys
	b.manifest.ID = "other"
	b.p.transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	b.p.generate = func(context.Context, ProbeModel) error { return nil }
	plan, err := b.p.Prepare(t.Context(), "https://fake.example/other.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.p.Add(t.Context(), plan, "different-key"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		p    *Manager
		want string
	}{{a.p, "test-key"}, {b.p, "different-key"}} {
		key, err := tc.p.secret(t.Context(), a.manifest.Secret.Name)
		if err != nil {
			t.Fatal(err)
		}
		if key != tc.want {
			t.Fatal("provider read another configuration's key")
		}
	}
}

func TestAlternateModelsPathCannotChangeOriginalOwnership(t *testing.T) {
	h := newHarness(t)
	h.add(t)
	other := alternateModelsPath(t, h.p)
	_, _ = other.Sync(t.Context(), "fake")
	h.manifest.Version = "2"
	h.manifest.Models[0].Name = "Updated model"
	if _, err := h.p.Sync(t.Context(), "fake"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(modelsFile(t, h.p), []byte("Updated model")) {
		t.Fatal("switching models path lost ownership of the original model name")
	}
}
