#!/usr/bin/env bash
# One package-level race shard; --plan lists the exact packages without running tests.
set -euo pipefail
if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "usage: $0 {engine|store|asr|rest} [--plan] | --check" >&2
  exit 2
fi

packages_for() {
  local group=$1 pkg selected
  while IFS= read -r pkg; do
    [[ -n "$pkg" ]] || continue
    case "$pkg" in
      "$module"/internal/core/engine|"$module"/internal/core/engine/*) selected=engine ;;
      "$module"/internal/core/store|"$module"/internal/core/store/*) selected=store ;;
      "$module"/internal/asr|"$module"/internal/asr/*) selected=asr ;;
      *) selected=rest ;;
    esac
    if [[ "$selected" == "$group" ]]; then printf '%s\n' "$pkg"; fi
  done <<< "$packages_text"
}

require_packages() {
  local selected
  selected=$(packages_for "$1")
  if [[ -z "$selected" ]]; then echo "empty race shard: $1" >&2; return 1; fi
  printf '%s\n' "$selected"
}

module=$(go list -m)
packages_text=$(go list ./...)
if [[ "$1" == --check && $# == 1 ]]; then
  selected=$(require_packages engine && require_packages store && require_packages asr && require_packages rest)
  diff -u <(printf '%s\n' "$packages_text" | LC_ALL=C sort) <(printf '%s\n' "$selected" | LC_ALL=C sort)
  printf 'Race shards cover all %s packages exactly once.\n' "$(printf '%s\n' "$selected" | awk 'END { print NR }')"
  exit 0
fi

case "$1" in
  engine|store|asr|rest) ;;
  *) echo "unknown race shard: $1" >&2; exit 2 ;;
esac
if [[ $# == 2 && "$2" != --plan ]]; then echo "unknown option: $2" >&2; exit 2; fi
selected=$(require_packages "$1")
if [[ ${2:-} == --plan ]]; then printf '%s\n' "$selected"; exit 0; fi

packages=()
while IFS= read -r pkg; do
  packages+=("$pkg")
done <<< "$selected"
limits=()
case "${RUNNER_OS:-}" in
  Windows) limits=(-parallel=2) ;;
  macOS) limits=(-p=2 -parallel=4) ;;
esac
exec go test -race -count=1 -timeout=20m "${limits[@]}" "${packages[@]}"
