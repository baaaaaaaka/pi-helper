#!/usr/bin/env bash
# Dispatch one module to a gpt-6.2-sol worker in its own worktree (docs/MODULES.md §1).
set -euo pipefail
id="$1"; root="$(cd "$(dirname "$0")/.." && pwd)"; wt="$root/../wt-$id"; br="mod/$id"
[ -d "$wt" ] || git -C "$root" worktree add -q "$wt" -b "$br"
task="/tmp/pih-research/work/$id.task.md"
sed -e "s#{ID}#$id#g" -e "s#{BRANCH}#$br#g" "$root/tasks/_common.md" > "$task"
cat "$root/tasks/$id.md" >> "$task"
cd "$wt"
exec cxp run --aaa -- codex exec -m gpt-6.2-sol -c model_reasoning_effort=xhigh -s workspace-write --add-dir "$root/.git" --add-dir /tmp/pih-research --skip-git-repo-check -C "$wt" -o "/tmp/pih-research/work/$id.out.md" "$(cat "$task")" > "/tmp/pih-research/work/$id.log" 2>&1
