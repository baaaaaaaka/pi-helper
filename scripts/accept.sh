#!/usr/bin/env bash
# Merge an accepted module branch into master; abort cleanly on any conflict
# so a half-merged tree can never be committed.
set -euo pipefail
cd "$(dirname "$0")/.."
br="$1"
[ -z "$(git status --porcelain --untracked-files=no)" ] || { echo "master is dirty"; exit 1; }
if ! git -c user.name="Devin" -c user.email="158243242+devin-ai-integration[bot]@users.noreply.github.com" merge -q --no-ff "$br" -m "merge $br"; then
  git diff --name-only --diff-filter=U
  git merge --abort
  echo "conflict: resolve on the branch (merge master into $br there), then retry"
  exit 1
fi
if git grep -nE '^(<<<<<<<|>>>>>>>) ' -- '*.go' '*.ts' '*.md' >/dev/null; then
  echo "conflict markers present after merge"; exit 1
fi
go build ./... && ./scripts/check.sh | tail -1
