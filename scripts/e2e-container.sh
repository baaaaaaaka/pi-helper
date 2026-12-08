#!/usr/bin/env bash
# Run the real-process E2E scenarios in a disposable offline container (e2e/scenarios/README.md).
# Usage: scripts/e2e-container.sh <scratch-dir> [go test args...]
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"; scratch="$1"; shift; mkdir -p "$scratch"
dev="${PIH_DEV_ASSETS:-$HOME/.local/share/pih-dev}"
cpu_flags=()
if [[ -n ${PIH_E2E_CPUSET:-} ]]; then cpu_flags=(--cpuset-cpus "$PIH_E2E_CPUSET"); fi
docker run --pull=never --rm --network none "${cpu_flags[@]}" --user "$(id -u):$(id -g)" --workdir /repo \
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
  --env "PIH_E2E_COLD_CONTROL=${PIH_E2E_COLD_CONTROL:-0}" \
  "${PIH_E2E_IMAGE:-pih-e2e:tmux}" sh -ec '
    export PATH=/pih-go/bin:/pih-node/bin:$PATH
    run=$(mktemp -d /scratch/scenario-run.XXXXXX)
    printf "Scenario reports: %s (relative to the scratch directory)\n" "${run##*/}"
    PIH_SCENARIO_CPU_SCALE=$(node ./e2e/harness/calibrate.mjs)
    export PIH_SCENARIO_CPU_SCALE
    export PIH_SCENARIO_NODE_CACHE="$run/node-compile"
    PI_OFFLINE=1 node --memory-reducer-gc-count=1 ./e2e/harness/warm-cache.mjs
    go build -buildvcs=false -o /scratch/pih ./cmd/pih
    status=0
    E2E_REPORT_DIR="$run/warm-verdicts" go test -race -count=1 "$@" ./e2e/scenarios/... || status=$?
    if [ "$PIH_E2E_COLD_CONTROL" = 1 ]; then
      unset PIH_SCENARIO_NODE_CACHE
      E2E_REPORT_DIR="$run/cold-verdicts" go test -race -count=1 -timeout=2m \
        -run "^TestR01_R02_R03_AnswerExactlyOnce$" ./e2e/scenarios/... || status=$?
      test -s "$run/cold-verdicts/R-1-2-3.json"
    fi
    exit "$status"
  ' sh "$@"
