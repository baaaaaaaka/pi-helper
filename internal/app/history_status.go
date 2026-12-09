package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/piagent"
)

const (
	historyStatusQuery   = "history-status"
	historyProbeTimeout  = 40 * time.Millisecond
	historySocketTimeout = 100 * time.Millisecond
	maxHistoryReplyBytes = 1 << 20
)

type HistoryActivityState string

const (
	HistoryIdle         HistoryActivityState = "idle"
	HistoryRunningTeams HistoryActivityState = "teams"
	HistoryRunningLocal HistoryActivityState = "local"
	HistoryWaiting      HistoryActivityState = "waiting"
	HistoryUnknown      HistoryActivityState = "unknown"
)

type HistoryActivity struct {
	Session session.SessionID
	State   HistoryActivityState
}

type HistoryStatus struct {
	Local            []HistoryActivity
	Teams            []session.SessionID
	LocalUnavailable bool
}

// HistoryStatusReader observes one Teams profile.
type HistoryStatusReader struct {
	runtimeDir, stateDir string
	mu                   sync.Mutex
	teamsPath            string
	resolvedTeams        bool
	bindings             historyBindingsReader
}

func NewHistoryStatusReader(runtimeDir, stateDir string) *HistoryStatusReader {
	return &HistoryStatusReader{runtimeDir: runtimeDir, stateDir: stateDir}
}

// Read returns available observations even if one source fails.
func (r *HistoryStatusReader) Read(ctx context.Context) (HistoryStatus, error) {
	var local []HistoryActivity
	var localErr error
	var worker sync.WaitGroup
	worker.Go(func() {
		probe, cancel := context.WithTimeout(ctx, historySocketTimeout)
		defer cancel()
		local, localErr = readLocalHistoryActivity(probe, r.runtimeDir)
	})
	teams, teamsErr := r.readTeams()
	worker.Wait()
	return HistoryStatus{Local: local, Teams: teams, LocalUnavailable: localErr != nil}, errors.Join(localErr, teamsErr)
}

func (r *HistoryStatusReader) readTeams() ([]session.SessionID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.resolvedTeams {
		profile := chteams.AuthProfile()
		tenant, err := chteams.ReadConfiguredTenant(profile)
		if err != nil {
			return nil, err
		}
		if tenant != "" {
			cfg := teamsScope(r.stateDir, tenant, profile)
			r.teamsPath = cfg.historyBindingsPath()
		}
		r.resolvedTeams = true
	}
	if r.teamsPath == "" {
		return nil, nil
	}
	return r.bindings.read(r.teamsPath)
}

func readLocalHistoryActivity(ctx context.Context, dir string) (_ []HistoryActivity, err error) {
	conn, err := requestBroker(ctx, dir, attachRequest{Kind: historyStatusQuery})
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	var result []HistoryActivity
	if err := json.NewDecoder(io.LimitReader(conn, maxHistoryReplyBytes)).Decode(&result); err != nil {
		return nil, err
	}
	if len(result) > hostSlots {
		return nil, errors.New("history activity exceeds host slot limit")
	}
	return result, nil
}

func (h *hostPool) historyActivity(ctx context.Context) []HistoryActivity {
	ctx, cancel := context.WithTimeout(ctx, historyProbeTimeout)
	defer cancel()
	hosts := h.hosts()
	results := make(chan HistoryActivity, hostSlots)
	var workers sync.WaitGroup
	for _, host := range hosts {
		workers.Go(func() {
			status, err := piagent.CheckHost(ctx, host.endpoint)
			if err != nil {
				h.log.failure("Pi host history status")
				results <- HistoryActivity{Session: host.id, State: HistoryUnknown}
				return
			}
			results <- HistoryActivity{Session: status.Session, State: historyActivityState(status)}
		})
	}
	workers.Wait()
	close(results)
	activity := make([]HistoryActivity, 0, len(results))
	for result := range results {
		activity = append(activity, result)
	}
	return activity
}

func historyActivityState(status piagent.HostStatus) HistoryActivityState {
	switch {
	case status.Question:
		return HistoryWaiting
	case status.Running && status.RunSource == "teams":
		return HistoryRunningTeams
	case status.Running || status.Shell:
		return HistoryRunningLocal
	default:
		return HistoryIdle
	}
}
