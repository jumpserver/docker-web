#!/usr/bin/env bash
# Smoke-test a locally built web:<version>-ee. No published ports or live mounts.
set -euo pipefail
image=${1:?Usage: tests/test_dual_engines.sh IMAGE}
info=$(docker image inspect -f '{{index .Config.Labels "org.jumpserver.web.engines"}} {{json .Config.Cmd}}' "$image")
[[ $info == 'nginx,jumpgate ["jumpgate"]' ]]
[[ "$(docker image inspect -f '{{index .Config.Labels "org.jumpserver.gateway.tlcp"}}' "$image")" == 1 ]]
run_without_razor=(docker run --rm --pull never --network none --add-host core:127.0.0.1
                   --add-host koko:127.0.0.1 --add-host host.docker.internal:127.0.0.1)
run=("${run_without_razor[@]}" --add-host razor:127.0.0.1)
cid=
cleanup() { if [[ -n "$cid" ]]; then docker rm -f "$cid" >/dev/null || true; fi; }
trap cleanup EXIT
probe() {
    for _ in {1..30}; do
        if docker exec "$cid" "$@" >/dev/null 2>&1; then return 0; fi
        [[ $(docker inspect -f '{{.State.Running}}' "$cid") == true ]] || break
        sleep 1
    done
    docker logs --tail 15 "$cid" >&2 || true
    return 1
}
# Both the installer's preflight and the default command re-exec as UID 65534.
"${run[@]}" --user 0:65534 -e JMS_WEB_ENGINE=jumpgate -e HTTP_PORT=80 "$image" check-migration
cid=$("${run[@]}" -d --user 0:65534 --tmpfs /run/jdmc-site/managed \
    --tmpfs /run/jdmc-site/cert --tmpfs /run/jdmc-site/gm \
    -e JMS_WEB_ENGINE=jumpgate -e HTTP_PORT=80 "$image")
probe setpriv --reuid=65534 --regid=65534 --clear-groups --no-new-privs jumpgate ctl --socket /run/jumpgate/control.sock ready
[[ $(docker exec "$cid" awk '/^Uid:/{print $2}' /proc/1/status) == 65534 ]]
docker exec "$cid" nginx -t
docker exec "$cid" nginx -s reload
# Older JDMC releases use an absolute adapter path. Check that each name
# resolves and executes before asserting the HTTP-only listener rejects TLCP.
for name in jms-gateway-adapter jumpgate-jms jumpwaf-jms; do
    adapter="/usr/local/bin/$name"
    [[ $(docker exec "$cid" readlink -f "$adapter") == /usr/local/bin/jms-gateway-adapter ]]
    [[ $(docker exec "$cid" "$adapter" console --help) == console ]]
    if docker exec "$cid" "$adapter" tlcp-status 2>/dev/null; then exit 1; fi
done
cleanup; cid=
# Native operation must not require a working adapter or gateway executable.
# NGINX must start before the Razor container (including NEC) has a DNS record.
cid=$("${run_without_razor[@]}" -d -e JMS_WEB_ENGINE=nginx -e HTTPS_PORT=0 -e USE_XPACK=1 -e RAZOR_ENABLED=1 \
    -e 'JMS_NGINX_STREAMS=server { listen 2222; proxy_pass 127.0.0.1:2200; }' \
    -v /dev/null:/usr/local/bin/jumpgate:ro -v /dev/null:/usr/local/bin/jms-gateway-adapter:ro "$image" nginx)
probe check http://127.0.0.1:51980/web/health/
docker exec "$cid" sh -ec 'test ! -x /usr/local/bin/jms-gateway-adapter; test ! -x /usr/local/bin/jumpgate'
config=$(docker exec "$cid" nginx -T)
[[ $config == *'server razor:8085 resolve;'* && $config == *'proxy_pass http://jms_nec;'* ]]
docker exec "$cid" nginx -s reload
docker exec "$cid" sh -ec 'test "$(readlink /proc/1/exe)" = /usr/sbin/nginx'
if "${run[@]}" "$image" invalid-engine; then echo 'Unknown engine was accepted' >&2; exit 1; fi
echo 'Both EE Web commands passed'
