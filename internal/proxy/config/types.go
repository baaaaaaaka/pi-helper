package config

import (
	"time"
)

const CurrentVersion = 1
const MinReaderVersion = 1
const SupportedReaderVersion = MinReaderVersion

type Config struct {
	Version      int
	MinReader    int
	ProxyEnabled *bool
	Profiles     []Profile
	Instances    []Instance
}

type Profile struct {
	ID              string
	Name            string
	Host            string
	Port            int
	User            string
	SSHArgs         []string
	RouteTargetHost string
	RouteTargetPort int
	CreatedAt       time.Time
}

const InstanceKindDaemon = "daemon"

type Instance struct {
	ID        string
	ProfileID string
	Kind      string
	// BrokerID is the stable logical identity of a proxy broker. It is kept
	// separate from the process PID because a supervisor may replace the
	// process while the instance record remains the same.
	BrokerID string
	// BrokerEpoch changes whenever a new daemon takes ownership of the
	// instance. It fences health/heartbeat updates from an older process.
	BrokerEpoch string
	// OwnerToken is an opaque lease token passed only to the daemon that won
	// the startup election. A stale daemon must not remove or heartbeat a new
	// owner record.
	OwnerToken string
	// OwnerAcquiredAt and OwnerLastSeenAt make the lease boundary explicit.
	// LastSeenAt remains the compatibility timestamp used by older callers;
	// new lifecycle code updates both values together.
	OwnerAcquiredAt     time.Time
	OwnerLastSeenAt     time.Time
	OwnerLeaseExpiresAt time.Time
	// RecoveryBudget is persisted across daemon and supervisor replacement.
	// In-memory retry counters alone are unsafe because a native supervisor can
	// restart the process and accidentally reset the budget.
	RecoveryBudget ProxyRecoveryBudget
	HTTPPort       int
	SocksPort      int
	DaemonPID      int
	StartedAt      time.Time
	LastSeenAt     time.Time
}

// ProxyRecoveryBudget is the durable circuit-breaker state for one proxy
// broker. The two counters distinguish tunnel-exit recovery from request
// failure recovery, while Blocked is the authoritative cross-process fence.
// All fields are additive so older readers can ignore the state safely.
type ProxyRecoveryBudget struct {
	RestartWindowStartedAt time.Time
	RestartAttempts        int
	RequestWindowStartedAt time.Time
	RequestAttempts        int
	Blocked                bool
	BlockedAt              time.Time
	LastReason             string
}
