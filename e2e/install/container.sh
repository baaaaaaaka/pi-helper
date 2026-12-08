#!/usr/bin/env bash
# Run L3 with the same offline toolchain image as scripts/e2e-container.sh.
set -euo pipefail
repo="$(cd "$(dirname "$0")/../.." && pwd)"
scratch="$(cd "${1:?Supply an existing writable scratch directory}" && pwd -P)"
dev="${PIH_DEV_ASSETS:-$HOME/.local/share/pih-dev}"
xz="$(readlink -f "$(command -v xz)")"
test -x "$xz"
node="$(readlink -f "$dev/node")"
pi="$dev/pi-1.8.0/lib/node_modules/@earendil-works/pi-coding-agent"

export GOPROXY=off GOSUMDB=off TMPDIR="$scratch"
mkdir -p "$scratch/assets" "$scratch/run"
go build -buildvcs=false -o "$scratch/assets/pih" "$repo/cmd/pih"
go build -buildvcs=false -o "$scratch/assets/pty" "$repo/node/pi-launcher/test/pty"
sha256sum "$dev/node.tar.xz" | awk '{print $1}' | grep -Fx '680d3f30b24a7ff24b98db5e96f294c0070f8f9078df658da1bce1b9c9873c88'
cp "$dev/node.tar.xz" "$scratch/assets/node.tar.xz"
tar -czf "$scratch/assets/runtime.tar.gz" -C "$repo" node/pi-launcher/src node/pih-control/src \
  node/pih-host/src node/pih-bridge/package.json node/pih-bridge/src
"$repo/e2e/install/pack-pi.sh" "$scratch" "$node" "$pi"

docker run --pull=never --rm --network none --user "$(id -u):$(id -g)" --workdir /repo \
  --mount "type=bind,src=$repo,dst=/repo,readonly" \
  --mount "type=bind,src=$(dirname "$(dirname "$(readlink -f "$(command -v go)")")"),dst=/pih-go,readonly" \
  --mount "type=bind,src=$(go env GOMODCACHE),dst=/modules,readonly" \
  --mount "type=bind,src=$scratch/assets,dst=/fixtures,readonly" \
  --mount "type=bind,src=$xz,dst=/usr/bin/xz,readonly" \
  --mount "type=bind,src=$scratch/run,dst=/scratch" \
  --env HOME=/scratch --env TMPDIR=/scratch --env GOCACHE=/scratch/go-cache --env GOMODCACHE=/modules \
  --env GOPROXY=off --env GOSUMDB=off --env PIH_INSTALL_TEST_FIXTURES=/fixtures \
  golang:1.25.11-bookworm /pih-go/bin/go test -race -v -count=1 ./e2e/install/...
