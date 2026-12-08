#!/usr/bin/env bash
set -euo pipefail

tag=${1:?Supply a release tag}
out=${2:?Supply an existing empty release directory}
semver='v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)'
if [[ ! "$tag" =~ ^$semver(-rc\.[1-9][0-9]*)?$ ]]; then
    echo "Invalid helper release tag: $tag" >&2
    exit 2
fi
test "$(git rev-parse "refs/tags/$tag^{commit}")" = "$(git rev-parse HEAD)"
test -d "$out"
test -z "$(ls -A "$out")"
out=$(realpath "$out")
version=${tag#v}

priority=p2
if [[ $(git cat-file -t "refs/tags/$tag") == tag ]]; then
    markers=$(git for-each-ref --format='%(contents)' "refs/tags/$tag" | awk '/^pih-auto-update-p[012]$/')
    case "$markers" in
        '') ;;
        pih-auto-update-p[012]) priority=${markers#pih-auto-update-} ;;
        *) echo "Expected one auto-update priority in $tag" >&2; exit 2 ;;
    esac
fi
printf '%s\n' "$priority" > "$out/pih-auto-update-$priority.txt"

for os in linux darwin windows; do
    suffix=
    if [[ "$os" == windows ]]; then suffix=.exe; fi
    for arch in amd64 arm64; do
        binary="$out/pih_${version}_${os}_${arch}$suffix"
        CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -buildvcs=true -trimpath \
            -ldflags '-s -w' -o "$binary" ./cmd/pih
        embedded=$(go version -m "$binary" | awk '$1 == "mod" {print $3}')
        if [[ "$embedded" != "$tag" ]]; then
            echo "$binary embeds $embedded, expected $tag" >&2
            exit 1
        fi
    done
done

git archive --format=tar.gz -o "$out/pih_runtime_$version.tar.gz" "$tag" \
    node/pi-launcher/src node/pih-control/src node/pih-host/src \
    node/pih-bridge/package.json node/pih-bridge/src
cp install.sh install.ps1 scripts/teams-auth-bootstrap.sh scripts/teams-auth-bootstrap.ps1 "$out/"
(cd "$out" && sha256sum -- * > checksums.txt)
