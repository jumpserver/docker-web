#!/bin/bash
# The selected engine is explicit. Never fall back on a startup error.
set -euo pipefail

# JDMC uses docker exec nginx -t/-s reload. Docker exec does not inherit
# exports from PID 1, so Compose sets the engine for these calls too.
if [[ ${0##*/} == nginx ]]; then
    if [[ ${JMS_WEB_ENGINE:-} == jumpgate || -S /run/jumpgate/control.sock ]]; then
        exec -a nginx /usr/local/bin/jms-gateway-adapter "$@"
    fi
    exec /usr/sbin/nginx "$@"
fi

prepare_nginx() {
    mkdir -p /etc/nginx/stream.d
    printf '%s\n' "${JMS_NGINX_STREAMS?Missing stream plan}" >/etc/nginx/stream.d/jms.conf
    printf '%s\n' "${JMS_NGINX_REAL_IP:-}" >/etc/nginx/conf.d/jms-real-ip.conf
    # The outer server resolves client IPs from the allowlisted load balancers.
    # Discard the raw chain on the internal hop. The redirect needs just the
    # published port, even for an IPv4:port or [IPv6]:port Docker mapping.
    export USE_LB=1
    if [[ -n ${HTTPS_PORT:-} ]]; then export HTTPS_PORT="${HTTPS_PORT##*:}"; fi

    # The Web probe runs before the upgrade starts the other containers.
    # Resolve receivers through Docker DNS at request time, also after restarts.
    cat >/etc/nginx/conf.d/jms-upstreams.conf <<'NGINX'
upstream jms_koko  { zone jms_koko 64k;  server koko:5000 resolve; }
upstream jms_kael  { zone jms_kael 64k;  server koko:8083 resolve; }
upstream jms_razor { zone jms_razor 64k; server razor:8084 resolve; }
upstream jms_nec   { zone jms_nec 64k;   server razor:8085 resolve; }
NGINX
    sed -i -e 's@proxy_pass http://koko:5000;@proxy_pass http://jms_koko;@' \
           -e 's@proxy_pass http://koko:8083;@proxy_pass http://jms_kael;@' \
           -e 's@proxy_pass http://razor:8084;@proxy_pass http://jms_razor;@' \
           -e 's@proxy_pass http://razor:8085;@proxy_pass http://jms_nec;@' \
           /etc/nginx/includes/{koko,kael,razor}.conf*
    cat >/etc/nginx/includes/00-gateway.conf <<'NGINX'
location ~ ^/(jumpgate|jumpwaf)(/|$) { return 404; }
location ~ ^/api/v1/common/(jumpgate|jumpwaf)/sso(/|$) { return 404; }
NGINX

    local ca=/etc/ssl/certs/ca-certificates.crt
    local name=${JUMPGATE_JDMC_SERVER_NAME:-jdmc.host.internal}
    [[ $name =~ ^[A-Za-z0-9._-]+$ ]] || { echo "Invalid JDMC server name" >&2; exit 1; }
    if [[ -s /run/jms-tls/jdmc.crt ]]; then ca=/run/jms-tls/jdmc.crt; fi
    sed -i "s|proxy_ssl_verify off;|proxy_ssl_verify on; proxy_ssl_trusted_certificate $ca; proxy_ssl_name $name; proxy_ssl_server_name on;|" /etc/nginx/includes/jdmc.conf*
}

case "${1:-}" in
    jumpgate)
        shift
        exec /usr/local/bin/jms-gateway-adapter "$@"
        ;;
    nginx)
        shift
        if (( $# == 0 )); then set -- -g 'daemon off;'; fi
        # Use the original CE initialization and native binary even when
        # the gateway executable, policy or control socket is unusable.
        if [[ ${JMS_WEB_ENGINE:-} == nginx ]]; then
            prepare_nginx
        fi
        export PATH="/usr/sbin:$PATH"
        exec /docker-entrypoint.sh nginx "$@"
        ;;
    check-migration|render|console)
        exec /usr/local/bin/jms-gateway-adapter "$@"
        ;;
    *)
        echo 'Usage: jms-web jumpgate|nginx [args...]' >&2
        exit 64
        ;;
esac
