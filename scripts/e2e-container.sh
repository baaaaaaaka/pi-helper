#!/usr/bin/env bash
# Run the real-process E2E scenarios in a disposable offline container (e2e/scenarios/README.md).
# Usage: scripts/e2e-container.sh <scratch-dir> [go test args...]
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"; scratch="$1"; shift; mkdir -p "$scratch"
dev="${PIH_DEV_ASSETS:-$HOME/.local/share/pih-dev}"
docker run --pull=never --rm --network none --user "$(id -u):$(id -g)" --workdir /repo \
  --mount "type=bind,src=$repo,dst=/repo,readonly" \
  --mount type=bind,src=/home/baka/project/codex-helper,dst=/cxp,readonly \
  --mount "type=bind,src=$(dirname "$(dirname "$(readlink -f "$(command -v go)")")"),dst=/pih-go,readonly" \
  --mount "type=bind,src=$(go env GOMODCACHE),dst=/modules,readonly" \
  --mount "type=bind,src=$(readlink -f "$dev/node"),dst=/pih-node,readonly" \
  --mount "type=bind,src=$dev/pi-1.8.0,dst=/pi,readonly" \
  --mount "type=bind,src=$scratch,dst=/scratch" \
  --env HOME=/scratch --env TMPDIR=/scratch \
  --env GOCACHE=/scratch/container-cache --env GOMODCACHE=/modules --env GOPROXY=off --env GOSUMDB=off \
  --env PIH_SCENARIO_CONTAINER=1 --env PIH_SCENARIO_BINARY=/scratch/pih \
  --env PIH_CXP_BASELINE_REPO=/cxp --env PIH_HOST_ENTRY=/repo/node/pih-host/src/main.ts \
  --env PIH_PI_ENTRY=/pi/lib/node_modules/@earendil-works/pi-coding-agent/dist/index.js \
  "${PIH_E2E_IMAGE:-pih-e2e:tmux}" sh -ec 'export PATH=/pih-go/bin:/pih-node/bin:$PATH; go build -buildvcs=false -o /scratch/pih ./cmd/pih; go test -race -count=1 "$@" ./e2e/scenarios/...' sh "$@"
