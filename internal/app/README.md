# pihd

`pih daemon run` starts the local daemon in the foreground. The OS service
manager owns restarts. `pih open <session-id>` opens a Pi terminal through the
local daemon. `pih history open <session-id>` uses the same entry point.

## Interfaces

- `Run` takes the local paths, clock, network stack, and Pi runtime factory.
  `ResolveTeams` reads the configured Teams profile and token location.
- `OpenTerminal` asks the local attach socket for a Pi host and holds the host
  reference until the terminal disconnects.
- `ReadSnapshot` reads the local or Teams JSON snapshot.
  `pih teams status` uses the Teams lease to judge the owner snapshot.
- `HistoryStatusReader` reads live activity through the authenticated local socket
  and durable Teams links from the selected profile's owner snapshot.

## Invariants

- The local socket uses a capability token and a private runtime directory.
  Windows uses a protected user ACL. The socket lock permits one daemon.
- The terminal and Teams share the host pool. Terminal attach checks the
  session path and header ID. A live attachment or turn prevents reaping.
  One worker processes reap requests, so host shutdown can wait without
  holding the local snapshot loop. Managed Node hosts limit V8 to one
  compaction per idle memory reduction cycle.
- The local stack stays active without Teams credentials or ownership. Only
  the Teams lease holder opens the business store, runs the engine, and
  drains CLI requests. Graph mutations check the lease fence before sending.
  Engine shutdown saves and stops idle Teams hosts before releasing ownership,
  so the next owner can open those sessions.
- The first owner prepares and opens the database before publishing its
  generation. A missing published database is an error. On transient identity
  errors the owner releases the lease and retries.
- The owner applies CLI Workflow changes before startup delivery and on the
  mailbox tick. It validates the private URL file outside the store
  transaction. Workflow delivery uses the fenced Teams HTTP client.
- Teams-launched Pi reads the selected PATH policy when a host starts. Local
  terminal opens use the daemon environment. Each new host resolves the
  current provider policy and proxy route. The host closes a private route on
  exit. Teams hosts get `PIH_TEAMS_CHILD` and `PIH_TEAMS_PARENT_PID`. The CLI entry
  comes from the launcher's `PIH_CLI_PATH` or the daemon executable. The host
  receives `PIH_CLI_PATH` and `PIH_CLI_DIR`.
- Terminal startup failures check the write lease for an SSH hint. Fork retries reuse the published child.
- The Teams owner routes remote turns through the shared mailbox. Each daemon
  claims requests on standby, checks the stop switch and records admission results.
- Managed Pi upgrades hold an authenticated connection while work drains and the
  version switches. New hosts take a reference to the current version at launch.
- Snapshot timestamps advance only when changed content is published.
  Writes are at least ten seconds apart. The Teams publisher refreshes its
  business projection after a store commit and checks gate expiry each tick.
- On Unix, `SIGUSR1` writes `goroutines.txt` in the private runtime directory.

## Tests

Run `go test -race -count=1 ./internal/app/...` from the repository root.
Run the `pih_daemon_integration` tests in a disposable Linux container with
loopback access, a built `pih`, Node, and the pinned Pi. Set
`PIH_M24_CONTAINER=1`, `PIH_M24_BINARY`, `PIH_HOST_ENTRY` and `PIH_PI_ENTRY`.
The performance test commands are in [e2e/perf](../../e2e/perf/README.md).
