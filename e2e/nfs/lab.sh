#!/usr/bin/env bash

start_lab() {
    docker network create --internal "$network" >/dev/null
    docker run -d --pull=never --name "$server" --network "$network" \
        --privileged --mount type=volume,destination=/export \
        --mount "type=bind,src=$repo/e2e/nfs/server.sh,dst=/server.sh,readonly" \
        --entrypoint /bin/sh "$image" /server.sh >/dev/null
    nfs_ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$server")
    timeout "$startup_limit" bash -ec '
        until docker exec "$1" rpcinfo -t localhost 100005 3 >/dev/null 2>&1; do
            test "$(docker inspect -f "{{.State.Running}}" "$1")" = true
            sleep 0.1
        done
    ' bash "$server"

    start_client "$a" host-a 3 /export
    start_client "$b" host-b 4.2 /
    timeout "$startup_limit" docker exec "$a" sh -ec 'echo shared > /share/.mount-probe'
    timeout "$startup_limit" docker exec "$b" sh -ec 'test "$(cat /share/.mount-probe)" = shared
        ln /share/.mount-probe /share/.mount-probe-link'
    timeout "$startup_limit" docker exec "$a" sh -ec 'test /share/.mount-probe -ef /share/.mount-probe-link'
}

start_client() {
    local container=$1 host=$2 version=$3 export_path=$4
    docker run -d --pull=never --name "$container" --hostname "$host" \
        --network "$network" --network-alias "$host" --privileged \
        --mount "type=bind,src=$scratch,dst=/test,readonly" \
        --mount "type=bind,src=$node,dst=/pih-node,readonly" \
        --mount "type=bind,src=$pi,dst=/pi,readonly" \
        --mount "type=bind,src=$repo/node,dst=/repo/node,readonly" \
        --entrypoint /bin/sleep "$image" infinity >/dev/null
    timeout "$startup_limit" docker exec "$container" sh -ec '
        if [ "$1" = 3 ]; then
            rpcbind -w
            rpc.statd --no-notify
        fi
        mkdir /share
        mount -t nfs -o "vers=$1,proto=tcp,nosharecache,retry=0" "$2" /share
        options=$(findmnt -n -o OPTIONS --mountpoint /share)
        case ",$options," in
            *",vers=$1,"*) ;;
            *) echo "unexpected NFS mount options: $options" >&2; exit 1 ;;
        esac
        findmnt -n -o SOURCE,FSTYPE,OPTIONS --mountpoint /share
    ' sh "$version" "$nfs_ip:$export_path"
}
