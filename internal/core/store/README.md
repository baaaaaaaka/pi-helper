# Teams store (M07a and M07c)

The store owns Teams business state in SQLite. It retains the cxp schema
and transactions from the frozen baseline, with a pih application ID.

Open using `OpenWith`. The engine uses `Store.Read` and `Store.Update`
with `Tx` for atomic updates. Supply the M02 lease through `Options.Lease`
when the database is shared.

- The owner fence guards writes and external send attempts.
- Admission commits the inbound window and cursor together.
- Outbox writes record the attempt before delivery. Ambiguous sends
  are reconciled against the channel.
- External calls and session file I/O run outside write transactions.
- Goal state is reserved for UX-DIFF R9.

The owner records rejected thinking levels with `Tx.RecordUnsupportedLevel`
inside `Store.Update`. Check them with `Tx.UnsupportedLevel` inside
`Store.Read`. Both methods implement the provider's `LevelLedger`.

- Schema migration 15 creates `unsupported_levels`.
- The key is the provider-qualified model, package version and level.
- Repeating the same observation keeps the first timestamp and changes no rows.

Run `go test -race -count=1 ./internal/core/store/... ./internal/provider/...`
and `./scripts/check.sh` from the repository root.

Outbox attempts retain their original chat for read-back after recreation.
History relocation updates both tracked sources and queued imports.
Mirror ownership and progress use indexed point lookups.

Tests copy an empty database for routine setup. Migration tests build their
own databases. A fault-injected migration is supplied to one OpenWith call,
so concurrent opens still use the default migrations. Each of the 12 model
seeds has a private store and clock.
The large-history test copies a read-only fixture with 100,000 unknown
rows and uses production queries and indexes on the copy.
Regenerate the fixtures from the repository root.

```sh
go run ./internal/core/store/testdata/storefixture empty internal/core/store/testdata/empty.sqlite
go run ./internal/core/store/testdata/storefixture unknown-history internal/core/store/testdata/unknown-history.sqlite.gz
```
Repeat under the race detector with `go test -race -count=5 -parallel=8 ./internal/core/store/...`.
