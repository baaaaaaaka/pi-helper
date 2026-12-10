#!/usr/bin/env bash
# Run the real-process E2E scenarios in a disposable offline container (e2e/scenarios/README.md).
# Usage: scripts/e2e-container.sh <scratch-dir> [--shard <0|1|2>] [go test args...]
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
scratch=${1:?Supply a writable scratch directory}
shift
shard=
if [[ ${1:-} == --shard ]]; then
  shard=${2:?Supply a scenario shard index}
  shift 2
  for arg in "$@"; do
    case "$arg" in
      -run|-run=*|--run|--run=*|-test.run|-test.run=*|--test.run|--test.run=*)
        echo "Use --shard or -run to select scenarios." >&2
        exit 2 ;;
    esac
  done
fi
mkdir -p "$scratch"
scratch=$(cd "$scratch" && pwd -P)
dev="${PIH_DEV_ASSETS:-$HOME/.local/share/pih-dev}"
cpu_flags=()
if [[ -n ${PIH_E2E_CPUSET:-} ]]; then cpu_flags=(--cpuset-cpus "$PIH_E2E_CPUSET"); fi
exec docker run --pull=never --rm --network none "${cpu_flags[@]}" --user "$(id -u):$(id -g)" --workdir /repo \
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
  "${PIH_E2E_IMAGE:-pih-e2e:tmux}" bash -euo pipefail -c '
    export PATH=/pih-go/bin:/pih-node/bin:$PATH
    shard=$1
    shift
    cold_control=TestR01_R02_R03_AnswerExactlyOnce
    if [[ -n "$shard" ]]; then
      pattern=$(go test -race -count=1 -list "^Test" ./e2e/scenarios/... | python3 .github/workflows/e2e-shard.py "$shard")
      if [[ "$PIH_E2E_COLD_CONTROL" == 1 && ! "$cold_control" =~ $pattern ]]; then
        printf "Cold control %s is not in scenario shard %s.\n" "$cold_control" "$shard" >&2
        exit 1
      fi
      printf "Scenario shard %s: %s\n" "$shard" "$pattern"
      set -- "$@" -run "$pattern"
    fi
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
        -run "^$cold_control$" ./e2e/scenarios/... || status=$?
      test -s "$run/cold-verdicts/R-1-2-3.json"
    fi
    exit "$status"
  ' bash "$shard" "$@"
