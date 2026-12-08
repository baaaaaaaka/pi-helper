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
  safety check with a five-minute production interval. Shared or unsupported
  filesystems use the configured stat intervals.
- One poll checks at most 64 sources and reads at most one batch of 256 KiB
  of transcript data. The Pi reader caps a batch at 1,024 complete lines.
  The reader used by rollout parity tests caps a batch at 32 records.
  Readers retain incomplete lines in memory and advance the cursor only
  across complete records.
- A receive walks all pages before admitting messages. A multi-page receive
  sets the chat's next eligible start from the page count. Activity scans
  keep their priority and honor that start.
- Usage reports sum assistant usage from native transcripts. A fork's copied
  entry IDs are charged to its parent. Control totals count each transcript
  once. Fork import validates the snapshot header against the child binding.

## Tests

```sh
go test -race -count=1 ./internal/core/engine/... ./internal/app/...
go test -run '^$' -bench 'BenchmarkHotMirrorNotDue|BenchmarkPi|BenchmarkQuietBindingsDispatch' -benchmem ./internal/core/engine/...
./scripts/check.sh
```

Engine tests use local fixtures, a fake channel and a fake agent.
See [the scenario README](../../../e2e/scenarios/README.md) for offline
container tests.
