package sessionlease

import (
	"crypto/sha256"
	"fmt"
)

// InspectSession finds a live writer using either the shared storage key or
// the absolute key used before the storage root became mount-independent.
func (m *Manager) InspectSession(path, id string) (Snapshot, error) {
	for _, key := range [...]string{SessionKey(m.root, path, id), path} {
		current, err := m.Inspect(key)
		if err != nil || !m.WriterGone(current) {
			return current, err
		}
	}
	oldID := fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\x00"+id)))
	for _, base := range [...]string{m.leaseBase(idKey, oldID), m.leaseBase(pathKey, path)} {
		current, _, err := currentSnapshot(base)
		if err != nil || !m.WriterGone(current) {
			return current, err
		}
	}
	return Snapshot{}, nil
}
