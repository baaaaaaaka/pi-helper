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
