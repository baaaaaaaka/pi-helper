#!/usr/bin/env bash
# Upgrade from a published release: install it with its own installer in an isolated home,
# let it write its state, replace the binary with the new build, and check the state survives.
# Usage: upgrade-from-release.sh <old-tag> <new-pih-binary>
set -euo pipefail
old=${1:?old release tag}
new=${2:?new pih binary}
repo=${GITHUB_REPOSITORY:-baaaaaaaka/pi-helper}
work=$(mktemp -d)
export HOME=$work/home XDG_CONFIG_HOME=$work/home/.config XDG_STATE_HOME=$work/home/.local/state XDG_DATA_HOME=$work/home/.local/share
mkdir -p "$HOME"
curl -fsSL --retry 3 -o "$work/install.sh" "https://github.com/$repo/releases/download/$old/install.sh"
sh "$work/install.sh" --repo "$repo" --version "$old" --dir "$work/bin" < /dev/null
pih=$work/bin/pih
"$pih" --version | grep -F "${old#v}" > /dev/null
"$pih" teams auth config --tenant-id upgrade-tenant --read-client-id upgrade-read --client-id upgrade-full > /dev/null
"$pih" teams status > /dev/null
# Replace by rename, as a self-update does; the old binary may still be mapped.
cp "$new" "$pih.new" && mv -f "$pih.new" "$pih"
cmp -s "$new" "$pih" || { echo "binary was not replaced" >&2; exit 1; }
config=$("$pih" teams auth config)
for line in "Tenant ID: configured" "Read client ID: configured" "Client ID: configured"; do
  grep -qxF "$line" <<< "$config" || { printf 'lost after upgrade from %s: %s\n%s\n' "$old" "$line" "$config" >&2; exit 1; }
done
"$pih" teams status > /dev/null
"$pih" teams doctor > /dev/null
echo "upgrade from $old: ok"
