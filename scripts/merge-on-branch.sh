#!/usr/bin/env bash
# Ask a worker to merge master into its module branch and resolve conflicts there.
set -euo pipefail
id="$1"; root="$(cd "$(dirname "$0")/.." && pwd)"; wt="$root/../wt-$id"
T="/tmp/pih-research/work/$id-merge.task.md"
printf '你在 pih 仓库的 worktree（分支 mod/%s）。任务：执行 `git -c user.name="baaaaaaaka" -c user.email="204809183+baaaaaaaka@users.noreply.github.com" merge master`，解决全部冲突，保留双方意图（master 上是其他执行者并行修复的结果；你的分支是 %s 的修复）。然后 `go build ./...`、`./scripts/check.sh`、冲突所涉包的 `go test -race -count=1` 全部通过后提交（git -c user.name="baaaaaaaka" -c user.email="204809183+baaaaaaaka@users.noreply.github.com" commit）。只做合并，不做新功能。完成后输出解决了哪些冲突、如何取舍。\n' "$id" "$id" > "$T"
git -C "$wt" merge --abort 2>/dev/null || true
cd "$wt"
exec cxp run --aaa -- codex exec -m gpt-6.2-sol -c model_reasoning_effort=xhigh -s workspace-write --add-dir "$root/.git" --add-dir /tmp/pih-research --skip-git-repo-check -C "$wt" -o "/tmp/pih-research/work/$id-merge.out.md" "$(cat "$T")" > "/tmp/pih-research/work/$id-merge.log" 2>&1
