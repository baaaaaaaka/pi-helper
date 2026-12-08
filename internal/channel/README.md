# Channel

`channel` defines the chat-service boundary. Adapters render neutral documents,
deliver inbound windows, post and edit messages, and expose typed outcomes.
The core treats service IDs, cursors and rendered bodies as opaque.

`Caps` declares sender identity, owner binding, receive model, editing,
thread topology, notifications and size limits. The zero values of the model
enums describe delegated owner identity, per-thread pull, standalone threads
and byte limits. Character limits count Unicode code points.

- `OpenThread(ctx, space, key, title)` reuses a thread for the same nonempty
  key. Nested channels scope the key to the space.
- `Receive` returns a complete window in admission order. The core deduplicates
  overlaps by chat and message ID. `WindowTooLarge` carries a skip cursor and
  leaves the admission cursor unchanged.
- Push windows carry a receipt and deadline. Acknowledge them through
  `PushAcker` after admission. An expired receipt leaves its window available
  for redelivery. Later updates wait behind that window.
- Writes make one attempt. `Ambiguous` leaves the outcome unknown. Reconcile
  with read-back when available. Treat chat, account and call throttles as
  separate scopes.
- A bot echo carries the bot sender ID. A delegated echo shares the owner's
  identity. Use the known send ID or marker for recognition. The visible-text
  hash can assist reconciliation.
- Editing helper posts and editing messages typed by the owner are separate
  capabilities.

`channeltest.New` supplies a delegated in-memory adapter.
`channeltest.NewBot` supplies a paired bot with push receipts, a 64-code-point
part limit, and no read-back, owner edits or markers. Both use deterministic
clocks that tests can adjust. Configure fixture capabilities and fault hooks
before exercising an adapter.

Call `channeltest.RunContract(t, factory)` with a fresh adapter and
service-side controls for each case. Run the module and repository checks with

```sh
go test -race -count=1 ./internal/channel/...
./scripts/check.sh
```
