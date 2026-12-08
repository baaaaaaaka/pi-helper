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
- The mirror checks tracked sources when they are due. Local Linux file
  events advance the matching deadline. Idle watched sources use a staggered
  ten-minute production safety check. Shared or unsupported filesystems use
  the configured stat intervals. Known cold baselines in watched directories
  use 64 offline rechecks per tick. File events put changes in the next batch.
- One poll starts at most 64 source checks within a 4 ms work slice and reads
  at most one 256 KiB transcript batch. A source check or commit in progress
  finishes atomically. Due work resumes after a 125 ms production delay.
  The Pi reader caps a batch at 1,024 complete lines.
  The reader used by rollout parity tests caps a batch at 32 records.
  Readers retain incomplete lines in memory and advance the cursor only
  across complete records.
- A receive walks all pages before admitting messages. A multi-page receive
  sets the chat's next eligible start from the page count. Activity scans
  keep their priority and honor that start. Each indexed receiver slice starts
  one chat. The next start waits for the smaller of one engine tick and one
  read-token interval. The sender uses the current write-token deadline.
  Queued turn retries keep their stored deadlines. Notification queries use
  the affected keys when the pending queue has rows.
- Usage reports count each transcript once and charge shared entries to the
  parent. Fork import checks the snapshot header against the child binding.
## Tests

```sh
go test -race -count=1 ./internal/core/engine/... ./internal/app/...
go test -run '^$' -bench 'BenchmarkHotMirrorNotDue|BenchmarkPi|BenchmarkQuietBindingsDispatch' -benchmem ./internal/core/engine/...
./scripts/check.sh
```
Engine tests use local fixtures, a fake channel and a fake agent.
See [the scenario README](../../../e2e/scenarios/README.md) for offline
container tests.
