#!/usr/bin/env sh
set -eu

usage() {
  printf '%s\n' 'pi-helper installer (no root required)' \
    'Usage: install.sh [--repo owner/name] [--version vX.Y.Z|latest] [--dir install-dir]'
}

fail() { printf '%s\n' "$*" >&2; exit 1; }

repo="${PIH_REPO:-baaaaaaaka/pi-helper}"
version="${PIH_VERSION:-latest}"
install_dir="${PIH_INSTALL_DIR:-$HOME/.local/bin}"
release_base="${PIH_RELEASE_BASE:-https://github.com}"
release_base="${release_base%/}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --repo|--version|--dir)
      [ "$#" -ge 2 ] || fail "Missing value for $1"
      case "$1" in
        --repo) repo="$2" ;;
        --version) version="$2" ;;
        --dir) install_dir="$2" ;;
      esac
      shift 2 ;;
    *) usage >&2; fail "Unknown option: $1" ;;
  esac
done

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail 'Use install.ps1 on Windows.' ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) fail 'Unsupported architecture.' ;;
esac
[ "$os/$arch" != linux/arm64 ] || fail 'The Linux arm64 release asset is unavailable.'

if [ "$version" = latest ]; then
  url=$(curl -fsSL -o /dev/null -w '%{url_effective}' "$release_base/$repo/releases/latest")
  version="${url##*/}"
fi
version="${version#v}"
case "$version" in
  [0-9]*[!a-zA-Z0-9.-]*|[!0-9]*|'') fail 'Invalid release version.' ;;
esac

asset="pih_${version}_${os}_${arch}"
url="$release_base/$repo/releases/download/v$version"
mkdir -p "$install_dir"
tmpdir=$(mktemp -d "$install_dir/.pih-install.XXXXXXXX")
trap 'rm -f "$tmpdir/$asset" "$tmpdir/checksums.txt"; rmdir "$tmpdir"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
curl -fsSL "$url/$asset" -o "$tmpdir/$asset"
curl -fsSL "$url/checksums.txt" -o "$tmpdir/checksums.txt"
expected=$(awk -v name="$asset" '$2 == name || $2 == "*" name {print $1}' "$tmpdir/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmpdir/$asset")
else
  actual=$(shasum -a 256 "$tmpdir/$asset")
fi
[ "$expected" = "${actual%% *}" ] || fail "Checksum verification failed for $asset"
chmod 755 "$tmpdir/$asset"
[ ! -d "$install_dir/pih" ] || fail 'The pih install target is a directory.'
mv -f "$tmpdir/$asset" "$install_dir/pih"
printf 'Installed %s\nRun pih setup to configure Pi.\n' "$install_dir/pih"
case ":$PATH:" in
  *":$install_dir:"*) ;;
  *) printf 'Add %s to PATH to use pih.\n' "$install_dir" ;;
esac
