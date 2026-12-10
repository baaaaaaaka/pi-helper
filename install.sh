#!/usr/bin/env sh
set -eu

usage() {
  printf '%s\n' 'pi-helper installer (no root required)' \
    'Usage: install.sh [--repo owner/name] [--version vX.Y.Z|latest] [--dir install-dir]'
}

fail() { printf '%s\n' "$*" >&2; exit 1; }
have_cmd() { command -v "$1" >/dev/null 2>&1; }

curl_run() {
  curl --connect-timeout 30 --max-time 300 -fsSL "$@"
}

http_get() {
  if have_cmd curl; then
    curl_run -o "$2" "$1"
  elif have_cmd wget; then
    wget --timeout=30 --tries=1 -q -O "$2" "$1"
  else
    fail 'Missing downloader: need curl or wget.'
  fi
}

get_latest_tag_from_redirect() {
  latest_url="$release_base/$repo/releases/latest"
  if have_cmd curl; then
    final=$(curl_run -o /dev/null -w '%{url_effective}' "$latest_url") || return 1
  elif have_cmd wget; then
    headers=$(wget --timeout=30 --tries=1 -qO /dev/null --max-redirect=0 --server-response "$latest_url" 2>&1 || true)
    final=$(printf '%s\n' "$headers" | awk '/^  Location: / {sub(/\r$/, "", $2); print $2; exit}')
  else
    return 1
  fi
  # Without a final release GitHub redirects /releases/latest to /releases.
  case "${final##*/}" in
    v[0-9]*) printf '%s\n' "${final##*/}" ;;
    *) return 1 ;;
  esac
}

get_latest_tag() {
  if tag=$(get_latest_tag_from_redirect); then
    printf '%s\n' "$tag"
    return
  fi
  http_get "$api_base/repos/$repo/releases/latest" "$tmpdir/latest.json" || return 1
  tag=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$tmpdir/latest.json")
  [ -n "$tag" ] || return 1
  printf '%s\n' "$tag"
}

verify_asset() {
  expected=$(awk -v name="$1" '$2 == name || $2 == "*" name {print $1}' "$tmpdir/checksums.txt")
  if have_cmd sha256sum; then
    actual=$(sha256sum "$tmpdir/$1")
  else
    actual=$(shasum -a 256 "$tmpdir/$1")
  fi
  [ "$expected" = "${actual%% *}" ] || fail "Checksum verification failed for $1"
}

resolve_entry_storage_path() {
  current="$1"
  max_hops=64
  hops=0
  while [ -L "$current" ]; do
    hops=$((hops + 1))
    [ "$hops" -le "$max_hops" ] || fail "Refusing to install through a symlink loop or chain deeper than $max_hops: $1"
    link=$(readlink "$current") || return 1
    case "$link" in
      /*) current="$link" ;;
      *) current="$(dirname "$current")/$link" ;;
    esac
  done
  [ ! -d "$current" ] || fail "The pih install target is a directory: $current"
  printf '%s\n' "$current"
}

publish_file() (
  source_path=$1
  dest_path=$2
  [ ! -L "$dest_path" ] && [ ! -d "$dest_path" ] || fail "Cannot replace $dest_path"
  if [ -f "$dest_path" ] && cmp -s "$source_path" "$dest_path" &&
    { [ ! -x "$source_path" ] || [ -x "$dest_path" ]; }; then
    return
  fi
  stage=$(mktemp "${dest_path}.XXXXXXXX")
  trap 'rm -f "$stage"' EXIT
  cp -p "$source_path" "$stage"
  mv -f "$stage" "$dest_path"
)

write_launcher() {
  cat > "$tmpdir/pi" <<'LAUNCHER'
#!/bin/sh
# pi-helper managed launcher
dir=$(CDPATH= cd -- "$(dirname "$0")" && pwd -P) || exit 1
PATH="$dir:$PATH"
IFS= read -r release < "$dir/.pih-runtime/current" || exit 1
export PATH
export PIH_EGRESS_DIR="$dir/.pih-runtime/$release/node/pih-control/src"
exec "$dir/pih" pi-launch "$@"
LAUNCHER
  chmod 755 "$tmpdir/pi"
  if [ -e "$install_dir/pi" ] || [ -L "$install_dir/pi" ]; then
    [ ! -L "$install_dir/pi" ] && [ -f "$install_dir/pi" ] &&
      grep -Fqx '# pi-helper managed launcher' "$install_dir/pi" ||
      fail "$install_dir/pi already exists. Choose a separate directory with --dir."
  fi
}

ensure_line() (
  file="$1"
  line="$2"
  if [ -f "$file" ] && grep -Fqx "$line" "$file"; then
    return
  fi
  mkdir -p "$(dirname "$file")"
  printf '\n%s\n' "$line" >> "$file"
)

escape_double_quotes() {
  printf '%s' "$1" | sed 's/[\\"\`$]/\\&/g'
}

escape_single_quotes() {
  printf '%s' "$1" | sed "s/'/'\\\\''/g"
}

write_posix_path_snippet() {
  path_escaped=$(escape_double_quotes "$install_dir")
  {
    printf '_pih_bin="%s"\n' "$path_escaped"
    cat <<'PATH_SNIPPET'
_pih_path=$_pih_bin
_pih_remaining=${PATH:+$PATH:}
while [ -n "$_pih_remaining" ]; do
  _pih_entry=${_pih_remaining%%:*}
  _pih_remaining=${_pih_remaining#*:}
  if [ "$_pih_entry" != "$_pih_bin" ]; then
    _pih_path="$_pih_path:$_pih_entry"
  fi
done
export PATH=$_pih_path
if IFS= read -r _pih_release < "$_pih_bin/.pih-runtime/current"; then
  export PIH_EGRESS_DIR="$_pih_bin/.pih-runtime/$_pih_release/node/pih-control/src"
fi
hash -r 2>/dev/null || true
unset _pih_bin _pih_release _pih_path _pih_remaining _pih_entry
PATH_SNIPPET
  } > "$tmpdir/path.sh"
  publish_file "$tmpdir/path.sh" "$snippet"
}

write_fish_path_snippet() {
  fish_path=$(printf '%s' "$install_dir" | sed 's/[\\"$]/\\&/g')
  {
    printf 'fish_add_path --move --path "%s"\n' "$fish_path"
    printf 'read --local pih_release < "%s/.pih-runtime/current"\n' "$fish_path"
    printf 'set -gx PIH_EGRESS_DIR "%s/.pih-runtime/$pih_release/node/pih-control/src"\n' "$fish_path"
  } > "$tmpdir/path.fish"
  publish_file "$tmpdir/path.fish" "$snippet"
}

write_csh_path_snippet() {
  csh_path=$(escape_single_quotes "$install_dir")
  {
    printf "set _pih_bin = '%s'\n" "$csh_path"
    cat <<'PATH_SNIPPET'
if ("$path[1]" != "$_pih_bin") set path = ( "$_pih_bin" $path:q )
set _pih_release = "`cat "$_pih_bin/.pih-runtime/current"`"
setenv PIH_EGRESS_DIR "$_pih_bin/.pih-runtime/$_pih_release/node/pih-control/src"
unset _pih_bin _pih_release
rehash
PATH_SNIPPET
  } > "$tmpdir/path.csh"
  publish_file "$tmpdir/path.csh" "$snippet"
}

bash_login_profile() {
  if [ -f "$HOME/.bash_profile" ]; then
    printf '%s\n' "$HOME/.bash_profile"
  elif [ -f "$HOME/.bash_login" ]; then
    printf '%s\n' "$HOME/.bash_login"
  else
    printf '%s\n' "$HOME/.profile"
  fi
}

update_shell_config() {
  config_root="${XDG_CONFIG_HOME:-$HOME/.config}"
  snippet_dir="$config_root/pih/shell"
  mkdir -p "$snippet_dir"
  shell_name=${SHELL:-sh}
  case "${shell_name##*/}" in
    fish)
      snippet="$config_root/fish/conf.d/pih-path.fish"
      mkdir -p "$(dirname "$snippet")"
      write_fish_path_snippet
      activation='source'
      ;;
    csh|tcsh)
      snippet="$snippet_dir/path.csh"
      write_csh_path_snippet
      activation='source'
      source_line="source '$(escape_single_quotes "$snippet")'"
      ensure_line "$HOME/.cshrc" "$source_line"
      if [ "${shell_name##*/}" = tcsh ] && [ -f "$HOME/.tcshrc" ]; then
        ensure_line "$HOME/.tcshrc" "$source_line"
      fi
      ;;
    *)
      snippet="$snippet_dir/path.sh"
      write_posix_path_snippet
      activation='.'
      quoted="\"$(escape_double_quotes "$snippet")\""
      source_line="[ -f $quoted ] && . $quoted"
      case "${shell_name##*/}" in
        bash) ensure_line "$(bash_login_profile)" "$source_line"; ensure_line "$HOME/.bashrc" "$source_line" ;;
        zsh) ensure_line "${ZDOTDIR:-$HOME}/.zprofile" "$source_line"; ensure_line "${ZDOTDIR:-$HOME}/.zshrc" "$source_line" ;;
        *) ensure_line "$HOME/.profile" "$source_line" ;;
      esac
      ;;
  esac
  printf 'Open a new shell, or run %s "%s" to update PATH.\n' "$activation" "$(escape_double_quotes "$snippet")"
}

publish_bridge() {
  bridge_src="$runtime_dir/$runtime_hash/node/pih-bridge"
  bridge_dir="$runtime_dir/pih-bridge"
  mkdir -p "$bridge_dir/src"
  for file in package.json src/identity.ts src/index.ts; do
    publish_file "$bridge_src/$file" "$bridge_dir/$file"
  done
}

runtime_entries='node/pi-launcher/src/main.ts node/pih-control/src/egress-preload.ts node/pih-host/src/main.ts
node/pih-bridge/package.json node/pih-bridge/src/identity.ts node/pih-bridge/src/index.ts'

runtime_complete() {
  for _pih_missing_entry in $runtime_entries; do
    [ -f "$1/$_pih_missing_entry" ] || return 1
  done
}

repair_runtime() (
  for entry in $runtime_entries; do
    dest="$2/$entry"
    parent=$(dirname "$dest")
    mkdir -p "$parent"
    real_parent=$(CDPATH= cd -- "$parent" && pwd -P)
    [ "$real_parent" = "$parent" ] || fail "Cannot replace $dest"
    publish_file "$1/$entry" "$dest"
  done
)

publish_runtime() {
  runtime_dir="$install_dir/.pih-runtime"
  mkdir -p "$runtime_dir"
  runtime_hash=$(awk -v name="$runtime_asset" '$2 == name || $2 == "*" name {print $1}' "$tmpdir/checksums.txt")
  target_runtime="$runtime_dir/$runtime_hash"
  if ! runtime_complete "$target_runtime"; then
    staged_runtime="$tmpdir/$runtime_hash"
    mkdir "$staged_runtime"
    tar -xzf "$tmpdir/$runtime_asset" -C "$staged_runtime"
    runtime_complete "$staged_runtime" || fail "The release runtime is missing $_pih_missing_entry."
    if [ ! -d "$target_runtime" ]; then
      mv -n "$staged_runtime" "$runtime_dir/"
    fi
    if ! runtime_complete "$target_runtime"; then
      repair_runtime "$staged_runtime" "$target_runtime"
    fi
  fi
  publish_bridge
  printf '%s\n' "$runtime_hash" > "$tmpdir/current"
  publish_file "$tmpdir/current" "$runtime_dir/current"
}

select_installed_release() {
  candidate="$tmpdir/$asset"
  for helper in "$candidate" "$install_dir/pih"; do
    [ -x "$helper" ] || continue
    if "$helper" install-bootstrap --help </dev/null 2>/dev/null |
      grep -Fq 'Select the verified installer release'; then
      "$helper" install-bootstrap "$candidate" "$version" "$tmpdir/$runtime_asset" </dev/null
      return
    fi
  done
}

first_run() {
  PATH="$install_dir:$PATH"
  export PATH
  export PIH_EGRESS_DIR="$runtime_dir/$runtime_hash/node/pih-control/src"
  if [ -t 0 ]; then
    "$install_dir/pih" setup
  elif (exec 3</dev/tty) 2>/dev/null; then
    "$install_dir/pih" setup </dev/tty
  else
    printf 'Rerun the installer in a terminal to finish Pi setup.\n'
    return
  fi
  "$install_dir/pi" install "$bridge_dir" </dev/null
}

repo="${PIH_REPO:-baaaaaaaka/pi-helper}"
version="${PIH_VERSION:-latest}"
install_dir="${PIH_INSTALL_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/pih/bin}"
release_base="${PIH_RELEASE_BASE:-https://github.com}"
release_base="${release_base%/}"
api_base="${PIH_API_BASE:-https://api.github.com}"
api_base="${api_base%/}"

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
    *) usage >&2; printf 'Unknown option: %s\n' "$1" >&2; exit 2 ;;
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

mkdir -p "$install_dir"
install_dir=$(CDPATH= cd -- "$install_dir" && pwd -P)
tmpdir=$(mktemp -d "$install_dir/.pih-install.XXXXXXXX")
trap 'rm -rf "$tmpdir"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [ "$version" = latest ]; then
  version=$(get_latest_tag) || fail 'Cannot determine the latest final release (none may be published yet). Pass --version vX.Y.Z, or a prerelease such as --version vX.Y.Z-rc.N.'
fi
version="${version#v}"
case "$version" in
  *[!a-zA-Z0-9.-]*|[!0-9]*|'') fail 'Invalid release version.' ;;
esac

asset="pih_${version}_${os}_${arch}"
runtime_asset="pih_runtime_${version}.tar.gz"
url="$release_base/$repo/releases/download/v$version"
write_launcher
http_get "$url/checksums.txt" "$tmpdir/checksums.txt"
http_get "$url/$asset" "$tmpdir/$asset"
http_get "$url/$runtime_asset" "$tmpdir/$runtime_asset"
verify_asset "$asset"
verify_asset "$runtime_asset"

alias_path="$install_dir/pi-helper"
if [ -e "$alias_path" ] || [ -L "$alias_path" ]; then
  [ -L "$alias_path" ] && [ "$(readlink "$alias_path")" = pih ] ||
    fail "Cannot replace $alias_path"
fi
storage=$(resolve_entry_storage_path "$install_dir/pih")
chmod 755 "$tmpdir/$asset"
mkdir -p "$(dirname "$storage")"
select_installed_release
publish_runtime
publish_file "$tmpdir/$asset" "$storage"
publish_file "$tmpdir/pi" "$install_dir/pi"
[ -L "$alias_path" ] || ln -s pih "$alias_path"
update_shell_config
printf 'Installed %s\n' "$install_dir/pih"
first_run
