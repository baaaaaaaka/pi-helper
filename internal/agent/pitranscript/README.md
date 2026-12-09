# Pi transcript records

`Read` converts a bounded batch from M08's `session.Reader` to records for
the engine mirror. `Decode` also works on entries in a fork snapshot.

- Prompts and assistant text use native entry IDs. Tool calls use stable
  IDs derived from the entry and tool call, with just the tool name as the
  summary. Arguments, tool results and reasoning are omitted.
- A native assistant stop without tool calls is a final candidate. For a
  managed run, its `pih.run` boundary selects the final assistant by ID.
  `pih.input` records point to user entries and identify their source.
- `ReadTree` reads a complete prefix for reconciliation and fork. It keeps
  branch relationships even when M08 cuts an oversized payload. Recovery
  requires positive input and boundary evidence on the same ancestor chain.
  Fork gives the caller only that chain.
- Checkpoints are M08's typed, newline-aligned checkpoints. If decoding
  fails, reopen at the last checkpoint the mirror successfully consumed.
  An entry from `session.ResumeMirror` with invalid JSON emits no output.

`go test -race -count=1 ./internal/agent/pitranscript/...`

`go test -run '^$' -bench BenchmarkReadTree -benchmem ./internal/agent/pitranscript`
