package provider

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/sqlitestate"
	"github.com/baaaaaaaka/pi-helper/internal/secrets"
)

var (
	ErrBusy        = errors.New("provider configuration is locked")
	ErrUninstalled = errors.New("provider package is not installed")
	ErrStale       = errors.New("provider package changed while preparing update")
)

type Options struct {
	ConfigPath string
	ModelsPath string
	Secrets    *secrets.Store
	Fetch      FetchSource
	Transport  http.RoundTripper
	Generate   GenerateProbe
}

type Manager struct {
	configPath, modelsPath string
	keys                   *secrets.Store
	fetch                  FetchSource
	transport              http.RoundTripper
	generate               GenerateProbe
	exchange               modelExchange
}

func New(options Options) *Manager {
	return &Manager{options.ConfigPath, options.ModelsPath, options.Secrets, options.Fetch, options.Transport, options.Generate, exchangeModels}
}

// Plan is the exact package shown to the user before approval.
type Plan struct {
	source   string
	manifest Manifest
	digest   string
}

type Approval struct {
	Source, Provider, Version, DefaultModel string
	Secret                                  Secret
	Origins, ProxyModels, Recommended       []string
	DefaultThinkingLevel                    Level
}

func (p Plan) Approval() Approval {
	m := p.manifest
	a := Approval{
		Source: p.source, Provider: m.ID, Version: m.Version, DefaultModel: m.DefaultModel,
		Secret: m.Secret, Origins: slices.Clone(m.Origins), Recommended: slices.Clone(m.Recommended), DefaultThinkingLevel: m.DefaultThinkingLevel,
	}
	if a.Secret.Import != nil {
		value := *a.Secret.Import
		a.Secret.Import = &value
	}
	for _, model := range m.Models {
		if model.RequiresProxy {
			a.ProxyModels = append(a.ProxyModels, model.ID)
		}
	}
	return a
}

func (p *Manager) Prepare(ctx context.Context, source string) (Plan, error) {
	m, err := p.load(ctx, source)
	if err != nil {
		return Plan{}, err
	}
	return p.plan(ctx, source, m)
}

func (p *Manager) load(ctx context.Context, source string) (Manifest, error) {
	if p.fetch == nil || source == "" || len(source) > maxSourceBytes {
		return Manifest{}, errors.New("provider package source is required")
	}
	data, err := p.fetch(ctx, source)
	if err != nil {
		return Manifest{}, err
	}
	return Decode(bytes.NewReader(data))
}

func (p *Manager) plan(ctx context.Context, source string, m Manifest) (Plan, error) {
	m, err := p.resolve(ctx, m)
	if err != nil {
		return Plan{}, err
	}
	data, err := json.Marshal(m)
	return Plan{source, m, digest(data)}, err
}

// Add applies the approved plan after retrieving and verifying its credential.
func (p *Manager) Add(ctx context.Context, plan Plan, key string) (Change, error) {
	if plan.digest == "" || p.keys == nil || p.generate == nil {
		return Change{}, errors.New("approved plan, secret store and Pi probe are required")
	}
	if err := secrets.Validate(plan.manifest.Secret.Name, key); err != nil {
		return Change{}, err
	}
	if err := p.verify(ctx, plan.manifest, key); err != nil {
		return Change{}, err
	}
	return p.apply(ctx, plan, install{key}, nil)
}

// Sync revalidates an existing subscription. The initial origin allowlist stays in force.
func (p *Manager) Sync(ctx context.Context, id string) (Change, error) {
	old, err := p.Status(ctx, id)
	if err != nil {
		return Change{}, err
	}
	plan, err := p.syncPlan(ctx, old)
	if errors.Is(err, ErrOrigin) {
		return Change{}, errors.Join(err, p.markOutside(ctx, old))
	}
	if err != nil {
		return Change{}, err
	}
	if plan.digest != old.digest {
		if err := p.verifyUpdate(ctx, plan); err != nil {
			return Change{}, err
		}
	}
	return p.apply(ctx, plan, update{}, &old)
}

func (p *Manager) syncPlan(ctx context.Context, old Status) (Plan, error) {
	m, err := p.load(ctx, old.Source)
	if err != nil {
		return Plan{}, err
	}
	if m.ID != old.Provider || m.Secret.Name != old.Secret {
		return Plan{}, errors.New("provider identity or secret name changed")
	}
	for _, origin := range m.Origins {
		if !slices.Contains(old.Origins, origin) {
			return Plan{}, fmt.Errorf("%w: %s", ErrOrigin, origin)
		}
	}
	return p.plan(ctx, old.Source, m)
}

func (p *Manager) verifyUpdate(ctx context.Context, plan Plan) error {
	if p.generate == nil {
		return errors.New("Pi probe is required")
	}
	key, err := p.secret(ctx, plan.manifest.Secret.Name)
	if err != nil {
		return err
	}
	return p.verify(ctx, plan.manifest, key)
}

func (p *Manager) readDB() (*sql.DB, error) { return sqlitestate.Open(p.configPath, true) }

// SecretGet implements pih secret get with one shell-safe argument.
func (p *Manager) SecretGet(ctx context.Context, args []string, output io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: pih secret get <name>")
	}
	key, err := p.secret(ctx, args[0])
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, key)
	return err
}

func (p *Manager) secret(ctx context.Context, name string) (string, error) {
	if p.keys == nil {
		return "", errors.New("provider secret store is required")
	}
	store, err := p.secretStore()
	if err != nil {
		return "", err
	}
	key, err := store.Get(ctx, name, p.authorizeSecret)
	if !missingSecret(err) && !errors.Is(err, ErrUninstalled) {
		return key, err
	}
	if err := p.migrateSecret(ctx, store, name); err != nil {
		return "", err
	}
	return store.Get(ctx, name, p.authorizeSecret)
}

func (p *Manager) secretStore() (*secrets.Store, error) {
	path, err := canonicalPublicationPath(p.configPath)
	if err != nil {
		return nil, err
	}
	return p.keys.ForConfig(path), nil
}

func canonicalPublicationPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(absolute)), nil
}

func (p *Manager) authorizeSecret(ctx context.Context, name string) error {
	db, err := p.readDB()
	if err != nil {
		return err
	}
	defer db.Close()
	status, err := readStatus(ctx, db, "secret", name)
	if err != nil {
		return err
	}
	return p.authorizeApproval(status)
}

func (p *Manager) authorizeApproval(status Status) error {
	doc, err := readDocument(p.modelsPath)
	if err != nil {
		return err
	}
	f, err := doc.provider(status.Provider)
	if err != nil {
		return err
	}
	return authorizeFields(f, status.Origins)
}

func authorizeFields(f fields, origins []string) error {
	if err := authorizeURL(f["baseUrl"], origins); err != nil {
		return err
	}
	models, err := parseModels(f["models"])
	if err != nil {
		return err
	}
	for _, model := range models {
		if raw := model.fields["baseUrl"]; raw != nil {
			if err := authorizeURL(raw, origins); err != nil {
				return err
			}
		}
	}
	return nil
}

func authorizeURL(raw json.RawMessage, origins []string) error {
	var addr string
	if err := json.Unmarshal(raw, &addr); err != nil {
		return ErrOrigin
	}
	return checkOrigin(addr, origins)
}
