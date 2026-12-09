# pih self-update

- `ReleaseSource.List` and `ReleaseSource.Index` read release metadata via the caller's HTTP client. The caller supplies the repository and proxy. `Download` and `DownloadBundle` check `checksums.txt` before handing temporary files to the installer.
- `SelectAutoUpdateCandidate` takes an explicit clock, platform, and update mode. P0 is eligible at publication, P1 after 48 hours, and P2 on manual update. Prereleases require opt-in.
- `Store.InstallBundle` places the verified Node files beside the version binary. A retry must supply the same archive.
- `Store.Install` verifies and publishes a manual candidate. `Store.Stage` takes a release digest and the snapshot from before the download. The launcher calls `ActivateStaged` with its readiness verifier.
- `Store.InstallNewer` checks the current version while holding the runtime lock. The verified installer uses `RepairBoot` to replace a corrupt selection record.
- `Store.Current` selects the last good runtime. `Rollback` atomically selects the previous runtime. The launcher and service caller own process lifecycle.
- Version binaries and their Node bundles are immutable. The boot selection is one typed SQLite snapshot. An interrupted or failed trial leaves the last good version active and keeps that candidate from being tried again. The update operation preserves all installed versions.
- Concurrent writers return `ErrBusy`. Callers can schedule another attempt. Repeated installs of identical bytes preserve the selection generation.

Tests

```sh
go test -race -count=1 ./internal/update/self/...
```
