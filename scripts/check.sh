#!/usr/bin/env bash
# Static checks every module must pass before acceptance (AGENTS.md, MODULES.md §4).
set -euo pipefail
cd "$(dirname "$0")/.."
unformatted=$(gofmt -l $(git ls-files '*.go'))
[ -z "$unformatted" ] || { echo "gofmt:"; echo "$unformatted"; exit 1; }
go vet ./...
exempt=$(grep -v '^#' scripts/ported-exempt.txt | sed '/^$/d' | sed 's#^#^#' | paste -sd'|' -)
src=$(git ls-files '*.go' | grep -v '_test.go$' | { [ -n "$exempt" ] && grep -Ev "$exempt" || cat; })
over=$("${GOBIN:-$HOME/go/bin}/gocyclo" -over 15 $src || true)
[ -z "$over" ] || { echo "gocyclo > 15:"; echo "$over"; exit 1; }
go run ./tools/lintlimits $src
go test ./internal/archtest/...
echo "check: ok"
