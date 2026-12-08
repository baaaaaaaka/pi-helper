package harness

import (
	"context"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
)

// SUT is the Teams helper under test: the pih binary run as a process
// (ProcessSUT).
//
// Lifecycle:
//   - Start begins listening and returns once the process is launched. It
//     does not wait for any Teams-visible effect; scenarios wait on those.
//   - Stop is a graceful shutdown (SIGTERM) and waits for the exit.
//   - Crash is SIGKILL. After Crash returns, the instance has no further
//     externally visible effect.
//   - Restart is Stop followed by Start on the same state.
//   - Service restart: a process that exits with ServiceRestartExitCode (75)
//     asks to be restarted on the same state, as its service supervisor
//     would do in production (the owner's `helper restart`). A new instance
//     is started on the same state unless the harness started, stopped or
//     crashed the SUT meanwhile; Instance() then reports the new instance
//     and the restart exit is not an ExitErr.
type SUT interface {
	Name() string
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Crash(ctx context.Context) error
	Restart(ctx context.Context) error
	Running() bool
	// Output is everything the SUT wrote to its stdout and stderr.
	Output() string
	// ExitErr is the process's exit error once it stopped on its own.
	ExitErr() error
	// Instance is the tag of the currently (or last) running instance; the
	// fake records it on every request.
	Instance() string
}

// ServiceRestartExitCode is the exit status by which a SUT process asks its
// supervisor for a restart on the same state ("restart me"; EX_TEMPFAIL).
const ServiceRestartExitCode = 75

// SUTConfig is what the harness hands to the SUT factory.
type SUTConfig struct {
	Env      *Env
	Graph    *fakegraph.Server
	Model    *fakemodel.Server
	Interval time.Duration
	// Seam is the scenario's test-seam setting (timing, host name).
	Seam Seam
	// Args are extra `pih teams run` flags (e.g. --machine-registry).
	Args []string
	// UserEnv are extra environment variables a user could set (e.g.
	// PIH_TEAMS_ASR_COMMAND, PATH).
	UserEnv map[string]string
	// Peer, when set, names a second helper on the same state (another
	// host sharing the home): its instances are tagged "pih-<Peer>-<n>".
	Peer string
	Logf func(format string, args ...any)
	Now  func() time.Time
}

// SUTFactory builds a SUT for a scenario.
type SUTFactory func(cfg SUTConfig) (SUT, error)

// ProcessFactory runs an already-built pih inside the scenario runner.
func ProcessFactory(binary string) SUTFactory {
	return func(cfg SUTConfig) (SUT, error) {
		if binary == "" {
			return nil, fmt.Errorf("missing pih binary")
		}
		args := []string{"teams", "run", "--machine-registry=false", "--auto-update=false", "--auto-service=false"}
		args = append(args, cfg.Args...)
		name := "pih"
		if cfg.Peer != "" {
			name += "-" + cfg.Peer
		}
		return NewProcessSUT(cfg, ProcessSpec{Name: name, Binary: binary, Args: args, Env: cfg.ProcessEnv, Now: cfg.Now}), nil
	}
}

// ProcessEnv provides the isolated user environment and the one test seam.
func (c SUTConfig) ProcessEnv(instance string) []string {
	env := map[string]string{"PATH": os.Getenv("PATH"), "TMPDIR": os.Getenv("TMPDIR"), "GOTRACEBACK": "all"}
	for k, v := range c.Env.Vars {
		env[k] = v
	}
	for k, v := range c.UserEnv {
		env[k] = v
	}
	env[EnvSeam] = c.Seam.Value(c.Graph.URL(), instance, c.Interval)
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}
