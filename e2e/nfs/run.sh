#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 1 ]]; then
    echo "Usage: $0 <writable scratch parent>" >&2
    exit 2
fi
repo=$(cd "$(dirname "$0")/../.." && pwd)
cd "$repo"
scratch=$(mktemp -d "${1%/}/pih-nfs.XXXXXXXX")
scratch=$(realpath "$scratch")
printf 'Logs and binaries: %s\n' "$scratch"
exec > >(tee "$scratch/run.log") 2>&1

image=${PIH_NFS_IMAGE:-cxp-drill-nfs:20261105}
node=$(realpath "${PIH_NFS_NODE:-$HOME/.local/share/pih-dev/node}")
pi=$(realpath "${PIH_NFS_PI:-$HOME/.local/share/pih-dev/pi-1.8.0}")
test -x "$node/bin/node"
test -r "$pi/lib/node_modules/@earendil-works/pi-coding-agent/dist/index.js"
docker image inspect "$image" >/dev/null
network=${scratch##*/}
server=$network-server
a=$network-a
b=$network-b
startup_limit=35s
phase_limit=45s

cleanup() {
    local status=$? container
    trap - EXIT
    set +e
    for container in "$a" "$b"; do
        if docker inspect "$container" >/dev/null 2>&1; then
            timeout 20s docker rm -fv "$container" >/dev/null || status=1
        fi
    done
    if docker inspect "$server" >/dev/null 2>&1; then
        docker logs "$server"
        docker stop -t 5 "$server" >/dev/null || status=1
        timeout 20s docker rm -fv "$server" >/dev/null || status=1
    fi
    if docker network inspect "$network" >/dev/null 2>&1; then
        docker network rm "$network" >/dev/null || status=1
    fi
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local
go test -c -race -o "$scratch/lease.test" ./internal/core/lease
go test -c -race -o "$scratch/nfs.test" ./e2e/nfs
go build -buildvcs=false -o "$scratch/pih" ./cmd/pih
cp "$(command -v strace)" "$scratch/strace"
mkdir "$scratch/trace-libs"
ldd "$scratch/strace" | awk '/libunwind.*=> \/[^ ]+/ {print $3}' |
    xargs -r -I '{}' cp -L '{}' "$scratch/trace-libs/"

source e2e/nfs/lab.sh
source e2e/nfs/scenarios.sh
start_lab
run_mailboxes
run_session
run_daemons
run_lease_contention
echo 'L2 NFS checks passed'
