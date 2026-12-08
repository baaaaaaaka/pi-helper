package delegate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
)

// RegistryChannel provides the registry transport and its owner identity.
type RegistryChannel interface {
	machineregistry.Graph
	Owner(ctx context.Context) (id, name string, err error)
}

type RegistryCard struct {
	InboxChat, InboxTitle string
	Draining              bool
}

// RegistryConfig configures the machine card publisher.
type RegistryConfig struct {
	Channel           RegistryChannel
	TenantID, OwnerID string
	// MachineID is the registry id (ResolveMachineID); Label is the name
	// people see; Host and Profile become aliases.
	MachineID, Label, Host, Profile string
	Version                         string
	// CachePath names the pih registry SQLite cache.
	CachePath string
	// Interval is the heartbeat (the card's TTL is three of them).
	Interval time.Duration
	Now      func() time.Time
}

// Registry publishes the local machine card and maintains its inbox locator.
type Registry struct {
	cfg   RegistryConfig
	store machineregistry.Store

	mu    sync.Mutex
	cache machineregistry.Cache
	owner string
}

// NewRegistry returns the publisher.
func NewRegistry(cfg RegistryConfig) *Registry {
	if cfg.Interval <= 0 {
		cfg.Interval = machineregistry.DefaultHeartbeatInterval
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Registry{cfg: cfg, owner: strings.TrimSpace(cfg.OwnerID), store: machineregistry.Store{Graph: cfg.Channel, CachePath: cfg.CachePath,
		Now: func() time.Time { return cfg.Now().UTC() }}}
}

// PaceWrites makes every Graph write of the registry (card posts and
// edits, meeting chat creation and renewal) wait for wait first: the
// engine's account write pacing, which the card shares with every other
// write of the helper. The engine calls it before it starts.
func (r *Registry) PaceWrites(wait func(ctx context.Context) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.store.Graph = pacedGraph{Graph: r.cfg.Channel, wait: wait}
}

// pacedGraph keeps registry writes under the account write budget.
type pacedGraph struct {
	machineregistry.Graph
	wait func(context.Context) error
}

func (g pacedGraph) SendHTML(ctx context.Context, chat, html string) (machineregistry.ChatMessage, error) {
	if err := g.wait(ctx); err != nil {
		return machineregistry.ChatMessage{}, err
	}
	return g.Graph.SendHTML(ctx, chat, html)
}

func (g pacedGraph) UpdateChatMessageHTML(ctx context.Context, chat, id, html string) error {
	if err := g.wait(ctx); err != nil {
		return err
	}
	return g.Graph.UpdateChatMessageHTML(ctx, chat, id, html)
}

func (g pacedGraph) CreateOrGetMeetingChatWindow(ctx context.Context, title, key string, start, end time.Time) (machineregistry.Chat, machineregistry.OnlineMeeting, error) {
	if err := g.wait(ctx); err != nil {
		return machineregistry.Chat{}, machineregistry.OnlineMeeting{}, err
	}
	return g.Graph.CreateOrGetMeetingChatWindow(ctx, title, key, start, end)
}

func (g pacedGraph) UpdateOnlineMeetingWindow(ctx context.Context, id string, start, end time.Time) (machineregistry.OnlineMeeting, error) {
	if err := g.wait(ctx); err != nil {
		return machineregistry.OnlineMeeting{}, err
	}
	return g.Graph.UpdateOnlineMeetingWindow(ctx, id, start, end)
}

// InboxKey is the channel key (meeting externalId) of the machine's inbox
// chat: requesters open the inbox by this key (the card's inbox_ref).
func InboxKey(tenantID, ownerID, machineID string) string {
	return machineregistry.InboxExternalID(machineregistry.RegistryKey(tenantID, ownerID), machineID)
}

// Publish writes the card: it makes sure the registry chat exists (and its
// meeting window is renewed), keeps the inbox meeting window open so
// requesters can still open the inbox by its key, and edits this machine's
// card message (or posts one).
func (r *Registry) Publish(ctx context.Context, card RegistryCard) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.store.Graph == nil || r.cfg.MachineID == "" || card.InboxChat == "" {
		return fmt.Errorf("registry: channel, machine id and inbox chat are required")
	}
	if r.store.CacheDatabase == nil {
		db, err := machineregistry.OpenCacheDB(r.cfg.CachePath)
		if err != nil {
			return err
		}
		r.store.CacheDatabase = db
	}
	if r.owner == "" {
		id, _, err := r.cfg.Channel.Owner(ctx)
		if err != nil {
			return err
		}
		r.owner = strings.TrimSpace(id)
		if r.owner == "" {
			return fmt.Errorf("registry owner id is required")
		}
	}
	cache := r.cache
	if cache.RegistryChatID == "" || cache.MeetingID == "" {
		ensured, err := r.store.Ensure(ctx, r.cfg.TenantID, r.owner)
		if err != nil {
			return err
		}
		cache = ensured.Cache
	}
	if !cache.NextRefreshAt.IsZero() && !r.now().Before(cache.NextRefreshAt) {
		next, _, err := r.store.RefreshMeeting(ctx, cache)
		if err != nil {
			return err
		}
		cache = next
	}
	next, err := r.keepInbox(ctx, cache, card)
	if err != nil {
		return err
	}
	cache = next
	next, _, _, err = r.store.Publish(ctx, cache, r.card(cache, card.Draining))
	if err != nil {
		return err
	}
	r.cache = next
	return nil
}

// keepInbox records the inbox in the cache and renews its meeting window
// when it is due (the engine created the chat with a short window).
func (r *Registry) keepInbox(ctx context.Context, cache machineregistry.Cache, card RegistryCard) (machineregistry.Cache, error) {
	key := machineregistry.InboxExternalID(cache.RegistryKey, r.cfg.MachineID)
	now := r.now()
	if cache.InboxExternalID == key && cache.InboxChatID == card.InboxChat && cache.InboxMeetingID != "" &&
		!cache.InboxNextRefreshAt.IsZero() && now.Before(cache.InboxNextRefreshAt) {
		return cache, nil
	}
	// createOrGet with the inbox key returns the engine's chat and its
	// meeting (it creates nothing new).
	info, mt, err := r.store.Graph.CreateOrGetMeetingChatWindow(ctx, card.InboxTitle, key, now.Add(-5*time.Minute), now.Add(machineregistry.DefaultWindowDuration))
	if err != nil {
		return cache, err
	}
	if info.ID != card.InboxChat {
		return cache, fmt.Errorf("registry: the inbox key opens chat %s, not the inbox %s", info.ID, card.InboxChat)
	}
	var end time.Time
	if mt.EndDateTime != "" {
		end, err = time.Parse(time.RFC3339Nano, mt.EndDateTime)
		if err != nil {
			return cache, fmt.Errorf("registry inbox meeting end: %w", err)
		}
	}
	if end.Before(now.Add(machineregistry.DefaultWindowDuration - machineregistry.DefaultRefreshInterval)) {
		if mt, err = r.store.Graph.UpdateOnlineMeetingWindow(ctx, mt.ID, now.Add(-5*time.Minute), now.Add(machineregistry.DefaultWindowDuration)); err != nil {
			return cache, err
		}
	}
	next := cache
	next.SchemaVersion = 1
	next.InboxMachineID = r.cfg.MachineID
	next.InboxExternalID = key
	next.InboxChatID = info.ID
	next.InboxMeetingID = mt.ID
	next.InboxMeetingEndDateTime = mt.EndDateTime
	next.InboxGeneration = shortHash("inbox-generation:"+mt.ID+":"+info.ID, 12)
	next.InboxValidatedAt = now
	next.InboxRefreshedAt = now
	next.InboxNextRefreshAt = now.Add(machineregistry.DefaultRefreshInterval)
	if _, err := r.store.SaveCache(next); err != nil {
		return cache, err
	}
	return next, nil
}

func (r *Registry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.store.CacheDatabase.Close()
}

func (r *Registry) card(cache machineregistry.Cache, draining bool) machineregistry.MachineCard {
	now := r.now()
	ttl := 3 * r.cfg.Interval
	caps := []string{"pih", "pi", "teams-helper", "teams-registry"}
	var aliases []string
	for _, a := range []string{r.cfg.Host, r.cfg.Profile} {
		if a = strings.TrimSpace(a); a != "" {
			aliases = append(aliases, a)
		}
	}
	label := strings.TrimSpace(r.cfg.Label)
	if label == "" {
		label = r.cfg.MachineID
	}
	return machineregistry.MachineCard{
		Kind:                     machineregistry.CardKind,
		RegistryKey:              cache.RegistryKey,
		MachineID:                r.cfg.MachineID,
		InstanceID:               fmt.Sprintf("worker_%s_%d", r.cfg.MachineID, os.Getpid()),
		MachineLabel:             label,
		HostLabel:                strings.TrimSpace(r.cfg.Host),
		Aliases:                  aliases,
		HelperProfile:            strings.TrimSpace(r.cfg.Profile),
		PIHVersion:               strings.TrimSpace(r.cfg.Version),
		Platform:                 machineregistry.MachinePlatform{OS: runtime.GOOS, Arch: runtime.GOARCH},
		Capabilities:             caps,
		CapabilityFingerprint:    machineregistry.CapabilityFingerprint(caps),
		Skills:                   []string{"pih"},
		ProtocolVersions:         []string{"pih-delegation-v1"},
		InboxRef:                 cache.InboxExternalID,
		InboxGeneration:          cache.InboxGeneration,
		Accepting:                !draining,
		Draining:                 draining,
		Revision:                 int(now.Unix()),
		Sequence:                 int(now.Unix()),
		HeartbeatIntervalSeconds: int(r.cfg.Interval.Seconds()),
		TTLSeconds:               int(ttl.Seconds()),
		PublishedAt:              now.Format(time.RFC3339Nano),
		ExpiresAt:                now.Add(ttl).Format(time.RFC3339Nano),
	}
}

func (r *Registry) now() time.Time { return r.cfg.Now().UTC() }

func shortHash(v string, n int) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:n])
}
