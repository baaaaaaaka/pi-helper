#!/bin/sh
set -eu

mount -t nfsd nfsd /proc/fs/nfsd
rpcbind -w
rpc.statd --no-notify
mkdir -p /var/lib/nfs/rpc_pipefs /var/lib/nfs/nfsdcld
mount -t rpc_pipefs sunrpc /var/lib/nfs/rpc_pipefs
nfsdcld -p /var/lib/nfs/rpc_pipefs -s /var/lib/nfs/nfsdcld
printf '/export *(rw,sync,no_subtree_check,no_root_squash,insecure,fsid=0)\n' > /etc/exports
exportfs -rav
rpc.nfsd -G 10 -V 3 -V 4.2 4

cleanup() {
    exportfs -au
    rpc.nfsd 0
}
trap cleanup EXIT
trap 'exit 0' INT TERM
rpc.mountd -F &
mountd=$!
cat /proc/fs/nfsd/versions
wait "$mountd"
