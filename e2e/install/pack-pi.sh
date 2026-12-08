#!/usr/bin/env bash
# Publish npm fixtures with their already installed dependency tree.
set -euo pipefail
root=$1
node=$2
src=$3
dir=$(mktemp -d "$root/pack.XXXXXXXX")
trap 'rm -rf "$dir"' EXIT
cp -a "$src" "$dir/package"
export npm_config_cache="$dir/npm-cache"
export NPM_CONFIG_UPDATE_NOTIFIER=false
for version in 1.8.0 1.8.1; do
  (
    cd "$dir/package"
    "$node/bin/node" -e '
      const fs = require("node:fs");
      const pkg = JSON.parse(fs.readFileSync("package.json"));
      pkg.version = process.argv[1];
      pkg.bundleDependencies = true;
      fs.writeFileSync("package.json", JSON.stringify(pkg));
    ' "$version"
    "$node/bin/node" "$node/lib/node_modules/npm/bin/npm-cli.js" pack --offline --ignore-scripts \
      --pack-destination "$root/assets" --loglevel=error
  )
done
