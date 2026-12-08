# Engine

The engine runs the receive, admission, command, turn, send,
reconciliation, notification, maintenance and update loops. The store owns
admission, outbox state and recovery. The engine reconciles possibly accepted
turns before further delivery and resolves unknown sends by read-back.

Use `New(Config)` with a store, a channel and an `Agent`. `QuestionAgent`
adds interactive questions. The engine uses the M06 command grammar and
message catalog. Goal reserves its command and storage fields.
`Config.SessionsDir` points to the Pi session root.

## Pi sessions

- Discovery scans project directories in bounded batches. A session binding
  uses the canonical file path and Pi header ID. The dashboard displays the
  header ID. Use the numbered list when several sessions share an ID.
- The live mirror uses `pih.input` to filter Teams inputs and answers from
  Teams-initiated runs. A managed final requires a completed `pih.run`.
  Native sessions use a tool-free assistant `stop` as the final.
- Mirror and history import share stable delivery keys. Explicit replay and
  new bindings use a separate namespace. Cursor and outbox records commit
  together. Startup catch-up suppresses completion notifications.

## Scheduling

- Healthy activity scans cover cold work chats. Hot and control chats keep
  timed polls. Scan outages use the existing paced and staggered fallback.
  First reads for recovery and chats with history still catch up directly.
- Linux file events advance mirror deadlines. Idle watched sources use a
  staggered ten-minute safety check. Other sources use configured stat
  intervals. Known cold baselines use 64 offline rechecks per tick.
- One poll starts at most 64 source checks within a 4 ms work slice and reads
  at most one 256 KiB transcript batch. A source check or commit in progress
  finishes atomically. Due work resumes after a 125 ms production delay.
  A batch contains up to 1,024 Pi lines or 32 rollout records. Readers
  keep incomplete lines in memory and advance across complete records.
- A receive walks all pages before admitting messages. A multi-page receive
  sets the chat's next eligible start from the page count. Activity scans
  keep priority and honor that start. Each receiver slice starts one chat.
  The next start waits for at most one engine tick or read-token interval.
  Sends honor account write tokens, the per-chat gap and stored retry deadlines.
- Usage reports count each transcript once and charge shared entries to the
  parent. Fork import checks the snapshot header against the child binding.
- If recording a Teams shutdown fails, the engine clears shutdown intent
  and wakes the receiver, activity scanner and turn runner.

## Tests

```sh
go test -race -count=1 ./internal/core/engine/...
# With 32 CPU busy loops running:
go test -race -count=3 -timeout=30m ./internal/core/engine/...
go test -run '^$' -bench 'BenchmarkHotMirrorNotDue|BenchmarkPi|BenchmarkQuietBindingsDispatch' -benchmem ./internal/core/engine/...
./scripts/check.sh
```
Engine tests use local fixtures, a fake channel and a fake agent.
The expired-steer and failed-shutdown tests use virtual time and require delivery before the maintenance fallback. Other waits use the Go test deadline.
Mirror notification and TUI drain tests pace chats at the fixture tick.
See [the scenario README](../../../e2e/scenarios/README.md) for offline container tests.
