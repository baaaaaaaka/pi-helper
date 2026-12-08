#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: teams-auth-bootstrap.sh [options]

Interactively configure Teams Graph auth, sign in, and bootstrap the Teams
helper service.

Options:
  --pih PATH    pih/pi-helper executable to run
  --tenant-id ID        Microsoft Entra tenant ID
  --client-id ID        Teams Graph write-capable public client ID
  --write-client-id ID  alias for --client-id (--chat-client-id is accepted too)
  --read-client-id ID   optional Teams Graph read-only public client ID
  --no-open-control     skip printing the control chat link
  -h, --help            show this help

The read client defaults to the write client. If you configure a separate
read client, the script signs in to both clients.

Environment defaults:
  PIH_TEAMS_SETUP_PIH
  PIH_TEAMS_SETUP_TENANT_ID or PIH_TEAMS_TENANT_ID
  PIH_TEAMS_SETUP_CLIENT_ID, PIH_TEAMS_SETUP_WRITE_CLIENT_ID,
  PIH_TEAMS_SETUP_CHAT_CLIENT_ID, or PIH_TEAMS_CLIENT_ID
  PIH_TEAMS_SETUP_READ_CLIENT_ID or PIH_TEAMS_READ_CLIENT_ID
EOF
}

pih="${PIH_TEAMS_SETUP_PIH:-}"
tenant_id="${PIH_TEAMS_SETUP_TENANT_ID:-${PIH_TEAMS_TENANT_ID:-}}"
client_id="${PIH_TEAMS_SETUP_CLIENT_ID:-${PIH_TEAMS_SETUP_WRITE_CLIENT_ID:-${PIH_TEAMS_SETUP_CHAT_CLIENT_ID:-${PIH_TEAMS_CLIENT_ID:-}}}}"
read_client_id="${PIH_TEAMS_SETUP_READ_CLIENT_ID:-${PIH_TEAMS_READ_CLIENT_ID:-}}"
no_open_control=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --pih)
      [ "$#" -ge 2 ] || { echo "missing value for --pih" >&2; exit 2; }
      pih="$2"
      shift 2
      ;;
    --tenant-id)
      [ "$#" -ge 2 ] || { echo "missing value for --tenant-id" >&2; exit 2; }
      tenant_id="$2"
      shift 2
      ;;
    --client-id|--write-client-id|--chat-client-id)
      [ "$#" -ge 2 ] || { echo "missing value for $1" >&2; exit 2; }
      client_id="$2"
      shift 2
      ;;
    --read-client-id)
      [ "$#" -ge 2 ] || { echo "missing value for --read-client-id" >&2; exit 2; }
      read_client_id="$2"
      shift 2
      ;;
    --no-open-control)
      no_open_control=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

section() {
  local title="$1"
  printf '\n============================================================\n'
  printf '%s\n' "$title"
  printf '============================================================\n\n'
}

fail() {
  printf 'Error: %s\n' "$*" >&2
  exit 1
}

resolve_pih() {
  if [ -n "$pih" ]; then
    return
  fi
  if command -v pih >/dev/null 2>&1; then
    pih="$(command -v pih)"
    return
  fi
  if command -v pi-helper >/dev/null 2>&1; then
    pih="$(command -v pi-helper)"
    return
  fi
  fail "could not find pih or pi-helper in PATH; rerun with --pih PATH"
}

prompt_required() {
  local name="$1"
  local prompt="$2"
  local value="$3"
  value="${value%$'\r'}"
  while [ -z "${value//[[:space:]]/}" ]; do
    printf '%s: ' "$prompt" >&2
    if ! IFS= read -r value; then
      fail "$name is required"
    fi
    value="${value%$'\r'}"
  done
  printf '%s' "$value"
}

run_pih() {
  "$pih" "$@"
}

section "STEP 1/4: Configure Teams Graph auth"
resolve_pih
tenant_id="$(prompt_required "tenant id" "Microsoft Entra tenant ID" "$tenant_id")"
client_id="$(prompt_required "client id" "Teams Graph public client ID" "$client_id")"
if [ -z "${read_client_id//[[:space:]]/}" ]; then
  read_client_id="$client_id"
fi

printf 'Using: %s\n' "$pih"
printf 'This writes local auth metadata only. Client IDs are not secrets.\n'
run_pih teams auth config \
  --tenant-id "$tenant_id" \
  --read-client-id "$read_client_id" \
  --client-id "$client_id"

section "STEP 2/4: Sign in with Microsoft device login"
printf 'A device login code may appear next. Open the shown URL, enter the code, and finish SSO/MFA.\n'
if [ "$read_client_id" != "$client_id" ]; then
  run_pih teams auth read
fi
run_pih teams auth full

section "STEP 3/4: Verify local Teams auth cache"
if [ "$read_client_id" != "$client_id" ]; then
  run_pih teams auth read-status
fi
run_pih teams auth full-status

section "STEP 4/4: Bootstrap the Teams helper service"
printf 'If Windows or WSL asks for permission, follow the prompt. When bootstrap asks for confirmation, type yes and press Enter.\n'
run_pih teams service bootstrap
run_pih teams service start
if [ "$no_open_control" -eq 0 ]; then
  run_pih teams control
fi

section "DONE"
printf 'Teams auth and service bootstrap completed.\n'
printf 'Next: open the Teams control chat and send help.\n'
