# M23 Skills

Manage Git-backed skill subscriptions, including synchronization, local change
review, push, and installation of the bundled `pih` skill. Pi loads these
exports from `~/.agents/skills`.

## Interfaces

- `NewManager` takes the config, cache, and home directories. Callers can
  supply a clock, a Git runner, and a writer for async sync diagnostics.
  Close `Manager.Store` when the caller finishes.
- `Manager` exposes `Add`, `List`, `Sync`, `Remove`, `LocalChanges`,
  `StartDailyAutoSync`, and `InstallBuiltins`.
- `Store` keeps subscriptions, sync state, installed files, and push reviews
  in typed tables in pih's `config.sqlite`.
- `PushConfirmedLocalChanges` stages reviewed local changes on the chosen
  branch and uses the caller's confirmation callbacks.

## Invariants

- An export belongs to pih when its pih manifest identifies the source and
  no cxp manifest is present. Installed cxp subscriptions appear in `List`
  as `managed by cxp`. pih reads their shared-directory manifests in place.
- pih refuses to replace unmanaged directories or overwrite local changes.
  The publish lock is shared with cxp so both tools check ownership before
  changing an export. Each exported directory is staged before publication.
- Git and file operations run outside SQLite transactions. Equal subscription
  and review rows skip writes. A failed sync keeps the prior install evidence.
- Mutating manager calls share a lock across processes and return
  `ErrOperationBusy` when it is held. Daily sync waits for completion through
  its returned channel. Explicit and daily batches run up to four sources at once.

## Tests

```sh
GOPROXY=off GOSUMDB=off GIT_ALLOW_PROTOCOL=file go test -race -count=1 ./internal/skills/...
GOPROXY=off GOSUMDB=off go test ./internal/skills -run '^$' -bench . -benchmem
./scripts/check.sh
```

The lifecycle test uses a local Git repository. Git LFS tests use a fake Git
runner or an in-memory HTTP response. SQLite tests cover rollback, unchanged
writes, review isolation, and portable manifests.
