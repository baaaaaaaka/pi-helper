# Engine

The engine handles receive, admission, commands, turns, sends, notifications, maintenance and updates.
The store owns admission, outbox state and recovery.

Use `New(Config)` with a store, a channel and an `Agent`. `QuestionAgent` adds interactive questions. The engine uses the M06 command grammar and
message catalog. `Config.SessionsDir` points to the Pi session root.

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

- Activity scans advance reads. Hot and control chats keep their timed
  polls. Idle streams with a cursor also get staggered direct safety reads
  within the read budget. Empty streams can rely on activity scans until
  the existing scan-outage fallback takes over. Parked chats get no reads.
- Confirming the fork history marker makes the child poll at the hot
  interval, including when confirmation comes from read-back.
- Read and admission failures and direct safety read recovery are logged at
  most once per category per 10 seconds, without chat IDs or message bodies.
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
- Outbox attempts retain the destination chat. Fork imports keep active snapshots
  and withhold completion after a known history rejection. Remote recovery uses
  mailbox and transcript evidence. Indexed ownership lookups cover cache misses.

## Tests

```sh
go test -race -count=1 ./internal/core/engine/...
go test -race -count=5 -parallel=8 ./internal/core/engine/...
go test -run '^$' -bench 'BenchmarkHotMirrorNotDue|BenchmarkPi|BenchmarkQuietBindingsDispatch' -benchmem ./internal/core/engine/...
./scripts/check.sh
```
Tests with elapsed-time limits run serially. The [offline scenarios](../../../e2e/scenarios/README.md) use fake Graph and real Pi.
