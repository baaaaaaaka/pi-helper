F4merge：master 上有一次未正确完成的合并（owner 的失误）：F4（"Bound daemon mirror polling and idle host work"，提交 996d8e6）与已合并的 F1（引擎会话来源改为 pi）在以下文件留下了冲突标记并被提交：
`internal/core/engine/import.go`（1 处）、`mirror.go`（5 处）、`mirror_rebind.go`（2 处）、`README.md`（1 处）。
任务：逐处解决冲突，**同时保留两边的意图**——F1 的 pi 会话来源（pitranscript、内部会话标识、`pih.input` 过滤、`pih.run` 边界）与 F4 的有界轮询、空闲不唤醒。用 `git show 996d8e6`、`git log -p` 查看两边的原始改动。然后 `go build ./...`、`./scripts/check.sh`、`go test -race -count=1 ./internal/core/engine/... ./internal/app/...` 全部通过后提交。
