#!/usr/bin/env bash
# Test the web-nginx stage without building Lina or Luna.
set -euo pipefail
image=${1:?Usage: test_nginx_cacheline.sh WEB_NGINX_IMAGE [QEMU_X86_64_STATIC]}
arch=$(docker image inspect -f '{{.Architecture}}' "$image")
run=(docker run --rm --pull=never --network none --platform "linux/$arch" --entrypoint sh)
module=/usr/lib/nginx/modules/ngx_cacheline_module.so

if [[ $arch != amd64 ]]; then
    "${run[@]}" "$image" -ec 'test ! -e "$1"; nginx -t' sh "$module"
    "${run[@]}" "$image" -c 'cat /etc/nginx/nginx.conf' | cmp - "$(dirname "$0")/../nginx.conf"
    exit 0
fi

qemu=${2:-/usr/bin/qemu-x86_64-static}
test -x "$qemu"
"${run[@]}" -v "$qemu:/qemu:ro" "$image" -ec '
    test -f "$1"
    nginx -t
    # The generic model omits the extended cache leaf used by glibc for Hygon.
    cpu=qemu64,vendor=HygonGenuine
    test "$(/qemu -cpu "$cpu" /usr/bin/getconf LEVEL1_DCACHE_LINESIZE)" = 1
    echo "events {} http {}" >/tmp/plain.conf
    if /qemu -cpu "$cpu" /usr/sbin/nginx -t -c /tmp/plain.conf 2>/tmp/plain.log; then
        echo "Base nginx no longer reproduces nginx#1555; review the workaround" >&2
        exit 1
    fi
    grep -F "ssi_command_hash_bucket_size: 1" /tmp/plain.log
    /qemu -cpu "$cpu" /usr/sbin/nginx -t 2>/tmp/fixed.log || { cat /tmp/fixed.log; exit 1; }
    grep -F "invalid CPU cache line size 1, using 64" /tmp/fixed.log
    /qemu -cpu EPYC,vendor=HygonGenuine /usr/sbin/nginx -t 2>/tmp/normal.log || { cat /tmp/normal.log; exit 1; }
    if grep -F "invalid CPU cache line" /tmp/normal.log; then exit 1; fi
' sh "$module"
