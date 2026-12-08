# M07a store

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

Run `go test -race -count=1 ./internal/core/store/...`.
The adjacent `store_m01_old` package holds the original M01 implementation.
