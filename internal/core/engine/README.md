# M07a engine

The engine runs the Teams receive, admission, command, turn, send,
reconciliation, notification, maintenance and update loops.

Use `New(Config)` with a store, an M04 channel and an `Agent`.
`QuestionAgent` adds interactive questions. The engine uses the M06
command grammar and message catalog. Goal reserves its command and
storage fields and replies with the catalog message for unavailable features.

<<<<<<< HEAD
## Pi sessions
=======
- The store owns admission, outbox state and recovery.
- A possibly accepted turn is reconciled before further delivery.
- A send with an unknown result is resolved by read-back.
- The receiver, mirror and sender wake when a transaction produces work.
- The engine uses the cxp transcript record contract for mirror parity.
  M07b supplies the Pi transcript and host adapters.
- The mirror schedules tracked sources by deadline. Linux local file events
  bring affected sources forward. Cold sources have a staggered safety check
  after at most five minutes with production timing. Shared and unsupported
  filesystems use the existing stat cadences.
- Each poll checks at most 64 sources and reads one source, up to 256 KiB of
  transcript data and 32 records. An incomplete record stays in memory.
  Only complete records advance the read cursor. The durable checkpoint
  still preserves the open turn and its delivery keys.
>>>>>>> mod/F4

- A complete receive walks every page before admitting messages. A
  multi-page receive sets the next eligible start for that chat from the
  number of pages read. Activity scans keep their priority and honor
  that start time.
- Model commands that only return usage do not start Pi model discovery.

Run `go test -race -count=1 ./internal/core/engine/...`.
Engine tests use local fixtures and a fake channel and agent.
- `Config.SessionsDir` is the Pi sessions root. M08 discovers project
  directories and reads complete JSONL entries incrementally.
- A binding uses the canonical path and the Pi header ID. The dashboard
  displays the header ID. If it is shared, use the numbered list to select
  the session.
- M07b decodes message content and provenance. The live mirror filters
  Teams inputs and answers from Teams-initiated runs. A managed final
  requires a completed `pih.run` boundary. Native sessions use the
  tool-free assistant `stop` as their final.
- The mirror and history import share stable entry delivery keys. An
  explicit replay or a new binding uses a separate namespace. The cursor
  and its outbox records commit together. Catch-up suppresses notifications.
- The store owns admission, outbox state and recovery. A possibly accepted
  turn is reconciled before further delivery. Unknown sends use read-back.

## Tests

```sh
go test -race -count=1 ./internal/core/engine/...
go test -run '^$' -bench '^BenchmarkPi' -benchmem ./internal/core/engine/transcript
./scripts/check.sh
```

Engine tests use local fixtures and a fake channel and agent. See
`e2e/scenarios/README.md` for the offline container commands.

The companion packages `internal/core/voice` and `internal/core/skillcmd`
have separate race tests.
