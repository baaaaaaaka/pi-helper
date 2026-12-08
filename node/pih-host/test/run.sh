#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.."

node_supported() {
    "$1" -e 'const [major, minor] = process.versions.node.split(".").map(Number);
        process.exit(major > 22 || (major === 22 && minor >= 19) ? 0 : 1)' 2>/dev/null
}

node_bin=node
if ! node_supported "$node_bin"; then
    node_bin="$HOME/.local/share/pih-dev/node/bin/node"
    node_supported "$node_bin" || { echo "M09 tests need Node 22.19 or later" >&2; exit 1; }
fi

if [[ ! -v PIH_FAKE_MODEL ]]; then
    scratch=$("$node_bin" -e 'const { mkdtempSync } = require("node:fs");
        console.log(mkdtempSync(require("node:path").join(require("node:os").tmpdir(), "m09-model-")))')
    trap 'rm -rf -- "$scratch"' EXIT
    export PIH_FAKE_MODEL="$scratch/pih-fakemodel"
    go build -o "$PIH_FAKE_MODEL" ./node/pih-host/test/fakemodel
fi

export PI_OFFLINE=1
"$node_bin" --test node/pih-host/test/*.test.ts node/pih-control/test/*.test.ts \
    node/pih-host/test/probes.ts node/pih-host/test/benchmark.ts
go test -race -count=1 ./node/pih-host/...
