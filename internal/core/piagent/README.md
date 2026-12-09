# Pi engine adapter

`Adapter` implements the Teams engine's `Agent` and `QuestionAgent` contracts. `ThreadID` encodes the canonical path and Pi
header ID together.

- `HostControl` supplies lifetime leases and owns startup, fencing, child
  hosts, shutdown and idle reaping. `ForkSnapshot.Write` publishes the chosen
  ancestor chain to a new path while the controller holds its write lease.
- The socket client authenticates with `hello`. One `deliver` submits a turn
  key. The host selects idle prompt or boundary injection. `Queue` explicitly
  requests follow-up after settle.
- A queued response confirms admission. `pih.input` confirms delivery.
  `pih.run` supplies the terminal status and points to the final assistant
  entry. The final assistant entry also supplies the actual provider/model
  for the Teams answer footer. A connection loss after possible admission returns
  `ErrUnknownOutcome`. The adapter never resends. A live handled event can
  complete an input without a run.
- The host reports an intermediate assistant reply when it starts the next
  model turn. The adapter forwards progress for its accepted run to the
  engine's durable outbox. A completed reply comes from `pih.run`.
- A terminal capacity error resumes with `continue` when Pi recorded the
  input. Each retry has its own native key so recovery can identify its
  outcome. Cancelling a native retry ends the run as interrupted.
- When an unbridged Pi holds the write lease, host startup reports contention
  before input admission. The engine holds the original request in its queue,
  records the next check in SQLite, and enqueues one read-only notice for it.
  A full local host pool also keeps the request queued and records a retry.
- Updated Pi system-prompt files are loaded before the next idle Teams
  prompt. Existing runs continue with the resources they started with.
- `Interrupt` targets a known native run or an exact queued input. For
  a mid-run connection, it tries delivered ancestor keys. The host still
  checks the exact current run ID. A run with no recoverable key cannot be
  targeted through this protocol.
- `Models` reads availability, names and thinking levels from the selected
  Pi installation. The host does not yet expose Teams questions. An optional
  `QuestionAgent` supplies delivery and answering when wired by the owner.

Live model and effort commands verify the selected values with the host.
Lookup can confirm recent runs in a large transcript without loading old
history. A mapped input with no end record is in progress.
An aborted end maps to the engine's interrupted result, with no final.
The engine reconciles an unfinished run after restart using its
existing interruption rules.

Run unit tests with `go test -race -count=1 ./internal/core/piagent/...`.
In an offline disposable container with Node 22 on PATH, set
`PIH_M07B_REAL=1`, `PIH_PI_ENTRY` to Pi 1.8.0's `dist/index.js`,
`PI_OFFLINE=1` and a writable `TMPDIR`. The same command then runs the
socket round trips against the real host and the repository fake model.

Remote runs use the host mailbox and the shared transcript. The owner
follows recorded acceptance across restarts. Input dispositions come from
the host connection, and steer and cancel are pinned to their target.
Live settings wait for the host to confirm Pi applied the values.
