# Teams channel

This package connects the channel boundary to Microsoft Graph with delegated
user credentials. It renders Teams HTML, reads messages and attachments, opens
meeting chats, transfers files, edits and annotates messages, and sends Teams
Workflow cards.

## Interfaces

- `New(Config)` returns a `channel.Channel`. Give it a full `TokenSource` and,
  when configured, a separate source for read credentials.
- `NewDelegatedAuth` uses the OAuth refresh grant and a `TokenLocation` in a
  private SQLite database. Close the source when its callers have drained.
- `OpenThread` uses the meeting creation key to reopen a standalone chat.
- `NodeMath` implements `MathRenderer`. Supply the managed Node executable
  as an absolute path in `NodeMath.Node` and set `Config.Math`. Each batch runs
  in a subprocess with a timeout and output limit. Formulas fall back to TeX
  when the renderer or a required font is unavailable. The renderer checks
  pixel limits before rasterization. A dependency load failure marks the
  runtime for reinstallation. The installer tests the replacement before publishing it.
- `NewWorkflowNotifier` sends one Adaptive Card with a configured webhook URL.

## Invariants

- Refresh acquires the slot's file lock, rereads the SQLite row, and persists a
  rotated token before releasing the lock. OAuth I/O runs outside SQLite
  transactions.
- Receive reads the complete bounded window before returning messages in
  admission order. A page-budget error carries a skip cursor.
- An ambiguous Graph POST is resolved by read-back. Its hidden marker uses
  the `pih-outbox:` namespace.
- The renderer uses the same visible-text hash as receive. The first part
  carries the mention and quote. The final part carries notes and files.

## Tests

```sh
go test -race -count=1 ./internal/channel/teams/...
go test ./internal/channel/teams -run '^$' -bench 'Benchmark(TeamsRead|RenderLongLine)' -benchmem
./scripts/check.sh
```

Tests use a loopback Graph fixture. `PIH_TEST_NODE` selects the Node executable
and defaults to Node on `PATH`. Set
`PIH_TEST_MATH_MODULES` to a local directory with the pinned `node_modules`
to exercise MathJax and resvg without a package download.

Receive and ReadBack reuse converted records within a single adapter when
the chat, owner and complete Graph message JSON match. The cache holds up
to 1,024 records and 4 MiB of input keys. Records above 32 KiB bypass the
cache. A cached record returns independent attachment and link slices.

```sh
go test -run '^$' -bench 'Benchmark(ReceiveOverlapConversion|PlainTextFromTeamsHTML)$' -benchmem ./internal/channel/teams/...
```
