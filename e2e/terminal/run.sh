#!/usr/bin/env bash
set -euo pipefail
repo="$(cd "$(dirname "$0")/../.." && pwd)"
scratch="$(realpath "$1")"
shift
dev="${PIH_DEV_ASSETS:-$HOME/.local/share/pih-dev}"

docker run --pull=never --rm --network none --user "$(id -u):$(id -g)" --workdir /repo \
  --mount "type=bind,src=$repo,dst=/repo,readonly" \
  --mount "type=bind,src=$(dirname "$(dirname "$(readlink -f "$(command -v go)")")"),dst=/pih-go,readonly" \
  --mount "type=bind,src=$(go env GOMODCACHE),dst=/modules,readonly" \
  --mount "type=bind,src=$(readlink -f "$dev/node"),dst=/pih-node,readonly" \
  --mount "type=bind,src=$dev/pi-1.8.0,dst=/pi,readonly" \
  --mount "type=bind,src=$scratch,dst=/scratch" \
  --env HOME=/scratch --env TMPDIR=/scratch \
  --env GOCACHE=/scratch/container-cache --env GOMODCACHE=/modules --env GOPROXY=off --env GOSUMDB=off \
  --env PIH_TERMINAL_CONTAINER=1 --env PIH_TERMINAL_BINARY=/scratch/pih-terminal \
  --env PIH_HOST_ENTRY=/repo/node/pih-host/src/main.ts \
  --env PIH_PI_ENTRY=/pi/lib/node_modules/@earendil-works/pi-coding-agent/dist/index.js \
  "${PIH_E2E_IMAGE:-pih-e2e:tmux}" sh -ec '
    command -v tmux >/dev/null || { echo "The offline terminal matrix requires tmux" >&2; exit 1; }
    tmux -V
    export PATH=/pih-go/bin:/pih-node/bin:$PATH
    go build -buildvcs=false -o "$PIH_TERMINAL_BINARY" ./cmd/pih
    go test -race -count=1 -v "$@" ./e2e/terminal/...
  ' sh "$@"
