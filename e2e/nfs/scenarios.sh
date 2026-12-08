#!/usr/bin/env bash

run_lease_contention() {
    local first second status=0
    docker exec "$a" mkdir /share/lease
    for client in "$a" "$b"; do
        local host
        host=$(docker exec "$client" hostname)
        timeout 150s docker exec \
            -e LEASE_MULTIHOST_DIR=/share/lease -e "LEASE_MULTIHOST_HOST=$host" \
            -e LEASE_MULTIHOST_SECONDS=120 -e GORACE=atexit_sleep_ms=0 "$client" \
            /test/lease.test -test.v -test.count=1 -test.run '^TestMultiHostContention$' \
            >"$scratch/lease-$host.log" 2>&1 &
        if [[ "$client" == "$a" ]]; then first=$!; else second=$!; fi
    done
    wait "$first" || status=1
    wait "$second" || status=1
    cat "$scratch/lease-host-a.log" "$scratch/lease-host-b.log"
    test "$status" = 0
    timeout "$phase_limit" docker exec -e LEASE_MULTIHOST_DIR=/share/lease \
        -e LEASE_MULTIHOST_VERIFY=1 -e GORACE=atexit_sleep_ms=0 "$b" \
        /test/lease.test -test.v -test.count=1 -test.run '^TestMultiHostContention$'
}

run_case() {
    local container=$1 test=$2 role=$3
    printf '\n%s on %s: %s\n' "$test" "$container" "$role"
    timeout "$phase_limit" docker exec -e "PIH_NFS_ROOT=/share/$test" -e "PIH_NFS_ROLE=$role" \
        -e GORACE=atexit_sleep_ms=0 "$container" /test/nfs.test -test.v -test.count=1 -test.run "^$test$"
}

expect_crash() {
    local status=0
    run_case "$1" "$2" crash || status=$?
    if [[ "$status" != 42 ]]; then
        echo "$2 crash: expected 42, got $status" >&2
        return 1
    fi
}

run_mailboxes() {
    run_case "$b" TestCLIMailbox submit
    expect_crash "$a" TestCLIMailbox
    run_case "$b" TestCLIMailbox recover
    run_case "$a" TestCLIMailbox verify
    run_case "$b" TestCLIMailbox drained

    run_case "$a" TestHostInbox submit
    expect_crash "$b" TestHostInbox
    run_case "$a" TestHostInbox unacknowledged
    run_case "$b" TestHostInbox recover
    run_case "$a" TestHostInbox verify
}

await_log() {
    local file=$1 pattern=$2
    if ! timeout "$phase_limit" bash -ec '
        until grep -Eq "$2" "$1"; do sleep 0.1; done
    ' bash "$file" "$pattern"; then
        printf 'Timed out waiting for %s in %s\n' "$pattern" "$file" >&2
        cat "$file" >&2
        return 1
    fi
}

run_session() {
    local log=$scratch/session.log writer pid
    run_case "$a" TestSessionWriter writer >"$log" 2>&1 &
    writer=$!
    await_log "$log" '^session writer ready '
    pid=$(awk '/^session writer ready / {print $4}' "$log")
    run_case "$b" TestSessionWriter busy
    docker exec "$a" kill -STOP "$pid"
    timeout "$phase_limit" docker exec "$a" sh -ec '
        until grep -q "^State:[[:space:]]*T" "/proc/$1/status"; do
            test -d "/proc/$1"
            sleep 0.1
        done
    ' sh "$pid"
    run_case "$b" TestSessionWriter stale
    docker exec "$a" kill -CONT "$pid"
    docker exec "$a" kill -USR1 "$pid"
    await_log "$log" '^session writer resumed$'
    run_case "$b" TestSessionWriter busy
    docker exec "$a" kill -USR2 "$pid"
    wait "$writer"
    cat "$log"
    run_case "$b" TestSessionWriter released
}

wait_graph() {
    local container=$1 role=$2 log=$3
    docker exec -e PIH_NFS_ROOT=/share/TestDaemonFixture -e "PIH_NFS_ROLE=$role" \
        -e TMPDIR=/share "$container" /test/nfs.test -test.v -test.run '^TestDaemonFixture$' \
        >"$log" 2>&1 &
    await_log "$log" '^Graph listener ready$'
}

start_daemon() {
    local container=$1 host=$2
    docker exec "$container" bash -ec '
        mapfile -d "" -t config < /share/TestDaemonFixture/env
        mkdir -m 700 /tmp/pih-runtime /tmp/pih-cache
        exec env -i "${config[@]}" PATH=/pih-node/bin:/usr/bin:/bin TMPDIR=/tmp \
            XDG_RUNTIME_DIR=/tmp/pih-runtime XDG_CACHE_HOME=/tmp/pih-cache \
            PIH_HOST_ENTRY=/repo/node/pih-host/src/main.ts \
            PIH_PI_ENTRY=/pi/lib/node_modules/@earendil-works/pi-coding-agent/dist/index.js \
            "PIH_TEST_ONLY_SEAM=endpoint=http://127.0.0.1:18080;instance=$1;timing=fast:250ms;timing.Takeover=3s" \
            LD_LIBRARY_PATH=/test/trace-libs /test/strace -qq -f \
            -e trace=open,openat,openat2 -o /tmp/wal.trace \
            /usr/bin/env -u LD_LIBRARY_PATH /test/pih daemon run
    ' bash "$host"
}

daemon_owner() {
    docker exec -e PIH_NFS_ROOT=/share/TestDaemonFixture -e "PIH_NFS_ROLE=$2" \
        -e GORACE=atexit_sleep_ms=0 "$1" /test/nfs.test -test.run '^TestDaemonLease$' |
        awk '/^daemon owner / {print $3,$4,$5}'
}

holds_wal() {
    docker exec "$1" sh -ec '
        for fd in /proc/"$1"/fd/*; do
            if [ "$(readlink "$fd")" = "$2-wal" ]; then exit 0; fi
        done
        echo "PID $1 has no open WAL for $2" >&2
        exit 1
    ' sh "$2" "$3"
}

run_daemons() {
    local first second owner pid gen db status=0 next_pid next_gen next_db
    wait_graph "$a" graph "$scratch/graph-host-a.log"
    wait_graph "$b" relay "$scratch/graph-host-b.log"
    start_daemon "$a" host-a >"$scratch/daemon-host-a.log" 2>&1 &
    first=$!
    await_log "$scratch/daemon-host-a.log" 'Teams lease: owner'
    owner=$(daemon_owner "$a" host-a)
    read -r pid gen db <<< "$owner"
    holds_wal "$a" "$pid" "$db"

    start_daemon "$b" host-b >"$scratch/daemon-host-b.log" 2>&1 &
    second=$!
    await_log "$scratch/daemon-host-b.log" 'Teams lease: live'
    test "$(daemon_owner "$b" host-a)" = "$owner"
    holds_wal "$a" "$pid" "$db"
    docker cp "$b:/tmp/wal.trace" "$scratch/host-b-standby.trace"
    assert_trace "$db" standby
    docker exec "$a" kill -KILL "$pid"
    wait "$first" || status=$?
    if [[ "$status" != 137 ]]; then
        echo "owner: expected SIGKILL exit 137, got $status" >&2
        return 1
    fi

    await_log "$scratch/daemon-host-b.log" 'Teams lease: owner'
    owner=$(daemon_owner "$b" host-b)
    read -r next_pid next_gen next_db <<< "$owner"
    (( next_gen > gen ))
    test "$db" != "$next_db"
    holds_wal "$b" "$next_pid" "$next_db"
    docker exec "$b" kill -TERM "$next_pid"
    wait "$second"
    docker cp "$b:/tmp/wal.trace" "$scratch/host-b.trace"
    docker cp "$a:/tmp/wal.trace" "$scratch/host-a.trace"
    assert_trace "$db" takeover
    printf 'pihd: generation %s (%s) -> %s (%s)\n' "$gen" "$db" "$next_gen" "$next_db"
    cat "$scratch/daemon-host-a.log" "$scratch/daemon-host-b.log"
}

assert_trace() {
    GORACE=atexit_sleep_ms=0 PIH_NFS_TRACE_DIR="$scratch" PIH_NFS_OLD_DB="$1" PIH_NFS_TRACE_PHASE="$2" \
        "$scratch/nfs.test" -test.v -test.count=1 -test.run '^TestDaemonTrace$'
}
