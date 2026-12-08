#!/usr/bin/env bash
set -euo pipefail

mode=${1:?Supply all or compat}
scratch=$(realpath "${2:?Supply an existing writable scratch directory}")
prefix=$(realpath "${3:?Supply the npm global prefix}")
pi=lib/node_modules/@earendil-works/pi-coding-agent/dist
node=$(dirname "$(dirname "$(readlink -f "$(command -v node)")")")
go=$(dirname "$(dirname "$(readlink -f "$(command -v go)")")")
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)

case "$mode" in all|compat) ;; *) echo "Unknown test group: $mode" >&2; exit 2 ;; esac
test -r "$prefix/$pi/index.js"
test -r "$prefix/$pi/cli.js"

docker run --pull=never --rm --network none --user "$(id -u):$(id -g)" --workdir /repo \
    --mount "type=bind,src=$repo,dst=/repo,readonly" \
    --mount "type=bind,src=$go,dst=/pih-go,readonly" \
    --mount "type=bind,src=$(go env GOMODCACHE),dst=/modules,readonly" \
    --mount "type=bind,src=$node,dst=/pih-node,readonly" \
    --mount "type=bind,src=$prefix,dst=/pi,readonly" \
    --mount "type=bind,src=$scratch,dst=/scratch" \
    --env HOME=/scratch --env TMPDIR=/scratch \
    --env GOCACHE=/scratch/go-cache --env GOMODCACHE=/modules \
    --env GOPROXY=off --env GOSUMDB=off --env GOTOOLCHAIN=local \
    --env PI_OFFLINE=1 --env PIH_M07B_REAL=1 \
    --env PIH_PI_ENTRY="/pi/$pi/index.js" \
    --env PIH_PI_CLI="/pi/$pi/cli.js" \
    golang:1.25.11-bookworm bash -euo pipefail -c '
        export PATH=/pih-node/bin:/pih-go/bin:$PATH
        status=0
        if [[ $1 == all ]]; then
            go build -o /scratch/pih-fakemodel ./node/pih-host/test/fakemodel
            go build -o /scratch/pih-pty ./node/pi-launcher/test/pty
            export PIH_FAKE_MODEL=/scratch/pih-fakemodel PIH_TEST_PTY=/scratch/pih-pty
            bash node/pih-host/test/run.sh
            node --test node/pi-launcher/test/*.test.ts
            go test -race -count=1 ./node/pi-launcher/...
        else
            node --test node/pih-host/test/compat.test.ts || status=1
        fi
        go test -race -count=1 -v ./internal/core/piagent/... || status=1
        exit "$status"
    ' bash "$mode"
