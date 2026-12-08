#!/usr/bin/env bash
# Static checks every module must pass before acceptance (AGENTS.md, MODULES.md §4).
set -euo pipefail
cd "$(dirname "$0")/.."
unformatted=$(gofmt -l $(git ls-files '*.go'))
[ -z "$unformatted" ] || { echo "gofmt:"; echo "$unformatted"; exit 1; }
go vet ./...
over=$("${GOBIN:-$HOME/go/bin}/gocyclo" -over 15 $(git ls-files '*.go' | grep -v '_test.go$') || true)
[ -z "$over" ] || { echo "gocyclo > 15:"; echo "$over"; exit 1; }
go run ./tools/lintlimits .
go test ./internal/archtest/...
echo "check: ok"
