# pih service

- `New` takes the platform, per-user config directories, a private host-local state directory, and an optional command runner. The CLI supplies platform identity and the stable pih executable path.
- `Install` writes the service configuration. `Bootstrap` installs and enables the backend under the same operation lock. `Run` controls enable, disable, start, stop, restart, and status. `Uninstall` stops the configured backend before removing it.
- Linux uses systemd --user when available, with a local supervisor fallback. macOS uses one LaunchAgent and reloads its plist on restart. Windows uses one interactive, least-privilege task. WSL tries a per-distro, per-user task, then UAC with notice, then Startup.
- The selected backend remains in effect until uninstalled. WSL verifies retirement of a scheduled task before installing Startup. The Startup entry is a one-shot request to start the Linux supervisor.
- The stable executable dispatches `daemon run` for the primary daemon and `teams service supervise --state-dir … --ready-fd=3` for the local supervisor. The CLI passes a signal-aware context and fd 3 to `Supervise`.
- Explicit start kicks a loaded, idle LaunchAgent or enables the scheduled task before running it.
- The CLI maps `teams service start` with `PIH_TEAMS_STARTUP_KICK=1` to `LoginStart`. A disabled installation ignores that request.
- The local supervisor holds a process lock and acknowledges stop after its child has exited. Its SQLite configuration keeps enable state across repeated installations.
- The CLI supplies a runtime resolver. The local supervisor uses the selected executable on each new start. Manual updates in the platform-scoped runtime store leave the current child running. The legacy store retains its restart behavior.

Tests

```sh
go test -race -count=1 ./internal/service/...
```
