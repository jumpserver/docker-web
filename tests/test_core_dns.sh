#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
image=$(awk '$1 == "FROM" && $2 ~ /^nginx:/ {print $2; exit}' "$root/Dockerfile")
tmp=$(mktemp -d)
network="web-core-${tmp##*/}"
web="" old="" replacement="" pinned=""
cleanup() {
  for id in "$web" "$pinned" "$old" "$replacement"; do
    if [[ -n "$id" ]]; then docker rm -fv "$id" >/dev/null; fi
  done
  docker network rm "$network" >/dev/null
  rm -rf "$tmp"
}
docker network create "$network" >/dev/null
trap cleanup EXIT

cat > "$tmp/backend.conf" <<'NGINX'
server {
    listen 8080;
    location / { return 200 "$hostname $request_uri"; }
    location /ws/ { return 200 "$hostname $request_uri $http_upgrade $http_connection"; }
}
NGINX

start_core() {
  docker run -d --network "$network" --network-alias "${2:-core}" --hostname "$1" \
    -v "$tmp/backend.conf:/etc/nginx/conf.d/default.conf:ro" "$image"
}

# Use the same site configuration and entrypoint as the Web image.
start_web() {
  docker run -d --network "$network" -p 127.0.0.1::80 -e KOKO_ENABLED=0 \
    -v "$root:/src:ro" "$@" "$image" bash -ec '
      mkdir -p /etc/nginx/sites-enabled
      cp /src/nginx.conf /etc/nginx/
      cp /src/default.conf /etc/nginx/conf.d/
      cp -r /src/includes /src/example /etc/nginx/
      cp /src/https_server.conf /etc/nginx/sites-enabled/
      cp /src/init.sh /docker-entrypoint.d/40-init-config.sh
      exec /docker-entrypoint.sh nginx -g "daemon off;"
    '
}

expect_response() {
  local path=$1 expected=$2 body="" i
  shift 2
  for ((i=0; i<25; i++)); do
    if body=$(curl --noproxy '*' -fsS --max-time 2 "$@" "http://$address$path" 2>/dev/null) &&
       [[ "$body" == "$expected" ]]; then return 0; fi
    sleep 1
  done
  echo "Expected '$expected' at $path, got '$body'" >&2
  return 1
}

check_routes() {
  local instance=$1 path
  for path in /core/auth/login/ '/api/health/?q=a%2Fb' /media/file /.well-known/oauth-authorization-server; do
    expect_response "$path" "$instance $path"
  done
  expect_response /ws/ "$instance /ws/ websocket upgrade" \
    -H 'Upgrade: websocket' -H 'Connection: upgrade'
}

old=$(start_core old)
web=$(start_web)
address=$(docker port "$web" 80/tcp)
check_routes old

# Both containers must coexist briefly so Docker cannot reuse the old IP.
replacement=$(start_core replacement)
docker rm -fv "$old" >/dev/null
old=""
check_routes replacement
echo 'Core routes followed the replacement without reloading Web'

# A hosts-file mapping must win over the Docker DNS alias.
old=$(start_core other pinned-target)
other_ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$old")
pinned=$(start_web --add-host "core:$other_ip")
address=$(docker port "$pinned" 80/tcp)
expect_response /api/health/ 'other /api/health/'
echo 'Explicit Core hosts-file mapping was preserved'
