package delegate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

const MetaMachineID = "machine_id"

// MachineIdentity supplies the local inputs to machine ID derivation.
// The caller can pass a deployment override without changing the stored ID.
type MachineIdentity struct {
	Host, User, Override string
}

// ResolveMachineID keeps the first derived ID, including across host renames.
func ResolveMachineID(st *store.Store, tenantID, ownerID string, machine MachineIdentity) (string, error) {
	if override := strings.TrimSpace(machine.Override); override != "" {
		return override, nil
	}
	if id, ok, err := st.Meta(MetaMachineID); err != nil || ok && strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id), err
	}
	host := strings.TrimSpace(machine.Host)
	if host == "" {
		host = "local"
	}
	scope := "core:" + strings.TrimSpace(tenantID) + ":" + strings.TrimSpace(ownerID)
	proposed := stableID("machine", []string{"v1", scope, host, strings.TrimSpace(machine.User), "primary"})
	id := proposed
	err := st.Update(func(tx *store.Tx) error {
		current, _, err := tx.Meta(MetaMachineID)
		if err != nil {
			return err
		}
		if current = strings.TrimSpace(current); current != "" {
			id = current
			return nil
		}
		return tx.SetMeta(MetaMachineID, proposed)
	})
	return id, err
}

func stableID(prefix string, parts []string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + ":" + hex.EncodeToString(sum[:])[:16]
}

// Identity is this machine's registry identity.
type Identity struct {
	MachineID, OwnerID, InboxKey string
}

func ResolveIdentity(st *store.Store, tenantID, ownerID string, machine MachineIdentity) (Identity, error) {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return Identity{}, errors.New("registry owner id is required")
	}
	id, err := ResolveMachineID(st, tenantID, ownerID, machine)
	if err != nil {
		return Identity{}, err
	}
	return Identity{MachineID: id, OwnerID: ownerID, InboxKey: InboxKey(tenantID, ownerID, id)}, nil
}

// Configure builds a protocol and a publisher for the same machine and inbox.
func Configure(ctx context.Context, st *store.Store, cfg RegistryConfig, machine MachineIdentity) (Identity, *Protocol, *Registry, error) {
	if cfg.Channel == nil {
		return Identity{}, nil, nil, errors.New("registry channel is required")
	}
	owner := strings.TrimSpace(cfg.OwnerID)
	if owner == "" {
		var err error
		owner, _, err = cfg.Channel.Owner(ctx)
		if err != nil {
			return Identity{}, nil, nil, err
		}
	}
	id, err := ResolveIdentity(st, cfg.TenantID, owner, machine)
	if err != nil {
		return Identity{}, nil, nil, err
	}
	cfg.OwnerID, cfg.MachineID = id.OwnerID, id.MachineID
	return id, New(id.MachineID), NewRegistry(cfg), nil
}
