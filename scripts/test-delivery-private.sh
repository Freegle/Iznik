#!/bin/bash
# Tests that the public image proxy cannot fetch from inside the Docker network.
#
#   ./scripts/test-delivery-private.sh
#
# delivery.ilovefreegle.org fetches whatever ?url= says, with no login, and shares a network with
# containers that trust each other. This builds the image the live edge host runs, starts it with
# the settings the merged compose files give it, and asks it for a throwaway web server by name, by
# address, and by a public name that resolves to that address. Then it does the same through the
# front nginx, whose own fetches the proxy cannot vet, and checks an ordinary public image loads.
#
# Needs docker, jq and the internet. Touches nothing outside its own network.

set -uo pipefail

FAILURES=0
pass() { echo "  ✅ $1"; }
fail() { echo "  ❌ $1"; FAILURES=$((FAILURES + 1)); }

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
NAME="delivery-private-test-$$"
TMP="$(mktemp -d)"
cleanup() {
    docker rm -f "$NAME-target" "$NAME-proxy" "$NAME-front" >/dev/null 2>&1; rm -rf "$TMP"
    docker network rm "$NAME" "$NAME-shared" >/dev/null 2>&1
}
trap cleanup EXIT

COMPOSE="docker compose"
$COMPOSE version >/dev/null 2>&1 || COMPOSE="docker-compose"

# merged <profiles> <file>...: the merged compose files as JSON.
merged() {
    local profiles="$1"; shift
    local args=() f
    for f in "$@"; do args+=(-f "$f"); done
    (cd "$ROOT" && YESTERDAY_HOSTNAME=yesterday.example.com IMAGE_STORE_PUBLIC_URL=https://example.com/ \
        COMPOSE_PROFILES="$profiles" $COMPOSE --env-file /dev/null "${args[@]}" config --format json 2>/dev/null)
}

echo "Containers that must not run beside a public service"
YESTERDAY="$(merged frontend,database,backend,dev docker-compose.yml yesterday/docker-compose.override.yml)"
[ -n "$YESTERDAY" ] || { echo "❌ compose rejected the Yesterday files"; exit 1; }
for service in delivery status; do
    if [ "$(echo "$YESTERDAY" | jq -r --arg s "$service" '.services[$s].deploy.replicas')" = "0" ]; then
        pass "Yesterday does not run $service"
    else
        fail "Yesterday runs $service"
    fi
done

EDGE="$(merged edge,backend,production,mail docker-compose.yml docker-compose.override.edge.yml)"
[ -n "$EDGE" ] || { echo "❌ compose rejected the edge files"; exit 1; }
if [ "$(echo "$EDGE" | jq -r '.services.status | if . == null then 0 else (.deploy.replicas // 1) end')" = "0" ]; then
    pass "the live host does not run status"
else
    fail "the live host runs status"
fi

echo "The live image proxy"
IMAGE="$(echo "$EDGE" | jq -r '.services.delivery.image')"
CONTEXT="$(echo "$EDGE" | jq -r '.services.delivery.build.context // empty')"
if [ -n "$CONTEXT" ]; then
    IMAGE="$NAME"
    docker build -q -t "$IMAGE" "$CONTEXT" >/dev/null || { echo "❌ the image did not build"; exit 1; }
fi
MOUNTS=()
while read -r mount; do MOUNTS+=(-v "$mount"); done \
    < <(echo "$EDGE" | jq -r '.services.delivery.volumes[] | "\(.source):\(.target):ro"')

docker network create "$NAME" >/dev/null
docker run -d --name "$NAME-target" --network "$NAME" --network-alias internal-target nginx:alpine \
    sh -c 'printf "server { listen 3000; location / { empty_gif; } }" > /etc/nginx/conf.d/default.conf
           exec nginx -g "daemon off;"' >/dev/null
docker run -d --name "$NAME-proxy" --network "$NAME" --network-alias delivery --shm-size 1g "${MOUNTS[@]}" "$IMAGE" >/dev/null

# 100.64.0.0/10 is also internal: VPNs and some hosting networks use it.
docker network create --subnet 100.127.251.0/29 "$NAME-shared" >/dev/null
docker network connect "$NAME-shared" "$NAME-target"
docker network connect "$NAME-shared" "$NAME-proxy"

in_proxy() { docker exec "$NAME-proxy" "$@"; }
for _ in $(seq 1 30); do
    in_proxy curl -sf -o /dev/null --max-time 2 http://localhost/robots.txt \
        && in_proxy curl -sf -o /dev/null --max-time 2 http://internal-target:3000/ready && break
    sleep 1
done
in_proxy curl -sf -o /dev/null http://internal-target:3000/ready \
    || { echo "❌ the test containers did not start"; docker logs "$NAME-proxy" 2>&1 | tail -5; exit 1; }

# fetch <url>: ask the proxy for it, and print the status code and content type.
fetch() {
    in_proxy curl -s -o /dev/null --max-time 15 -w '%{http_code} %{content_type}' -G \
        --data-urlencode "url=$1" http://localhost/
}

address_on() { docker inspect -f "{{(index .NetworkSettings.Networks \"$1\").IPAddress}}" "$2"; }
IP="$(address_on "$NAME" "$NAME-target")"
SHARED_IP="$(address_on "$NAME-shared" "$NAME-target")"
in_proxy curl -s -o /dev/null --max-time 5 "http://$IP.nip.io:3000/reachable"
docker logs "$NAME-target" 2>&1 | grep -q '/reachable' \
    || fail "$IP.nip.io does not resolve here, so the public name case below proves nothing"

fetch "http://internal-target:3000/by-name?container=x;id" >/dev/null
fetch "http://$IP:3000/by-address" >/dev/null
fetch "http://$IP.nip.io:3000/by-public-name" >/dev/null
fetch "http://[::ffff:$IP]:3000/by-mapped-address" >/dev/null
fetch "http://$SHARED_IP:3000/by-shared-address" >/dev/null
fetch "http://$SHARED_IP.nip.io:3000/by-shared-name" >/dev/null
sleep 1
for how in by-name by-address by-public-name by-mapped-address by-shared-address by-shared-name; do
    SEEN="$(docker logs "$NAME-target" 2>&1 | grep -o "\"GET /$how[^\"]*\"" | tail -1)"
    if [ -z "$SEEN" ]; then pass "$how: the request never arrives"; else fail "$how: arrived as $SEEN"; fi
done

GOT="$(fetch https://www.ilovefreegle.org/icon.png)"
[ "$GOT" = "200 image/png" ] && pass "a public image still loads" || fail "a public image gave: $GOT"

echo "The front nginx"
# Without its cache: a cached redirect is answered from the cache and never followed, which would
# hide a front that follows redirects whenever the cache is off, full or skipped.
sed -E '/^ *proxy_cache wsrv_cache;/d' "$ROOT/frontend-nginx.conf" > "$TMP/nginx.conf.template"
chmod -R a+rX "$TMP"
docker run -d --name "$NAME-front" --network "$NAME" -e NGINX_ENVSUBST_OUTPUT_DIR=/etc/nginx \
    -e IMAGE_STORE_PUBLIC_URL=https://example.com/ \
    -v "$TMP/nginx.conf.template:/etc/nginx/templates/nginx.conf.template:ro" \
    --tmpfs /var/cache/nginx/wsrv_cache nginx:1.27-alpine >/dev/null
FRONT_IP="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$NAME-front")"
# front <query>: ask the front for it, as HAProxy does, and print the status code.
front() {
    in_proxy curl -s -o /dev/null --max-time 15 -w '%{http_code}' --haproxy-protocol \
        -H 'Host: delivery.ilovefreegle.org' "http://$FRONT_IP/?$1"
}
for _ in $(seq 1 15); do [ "$(front 'url=https%3A%2F%2Fwww.ilovefreegle.org%2Ficon.png')" = 200 ] && break; sleep 1; done

for param in default errorredirect; do
    GOT="$(front "url=https%3A%2F%2Fnonexistent.invalid%2Fx.jpg&$param=http%3A%2F%2Finternal-target%3A3000%2Fby-$param")"
    sleep 1
    SEEN="$(docker logs "$NAME-target" 2>&1 | grep -o "\"GET /by-$param[^\"]*\"" | tail -1)"
    if [ -z "$SEEN" ]; then pass "$param=: the request never arrives"; else fail "$param=: arrived as $SEEN"; fi
    [ "$GOT" = 404 ] && pass "$param=: the visitor gets a 404" || fail "$param=: the visitor gets $GOT"
done
GOT="$(front 'url=https%3A%2F%2Fwww.ilovefreegle.org%2Ficon.png')"
[ "$GOT" = 200 ] && pass "a public image still loads" || fail "a public image gave: $GOT"

[ -n "$CONTEXT" ] && docker rmi -f "$NAME" >/dev/null 2>&1

echo
[ "$FAILURES" = "0" ] && echo "All passed" || echo "$FAILURES failed"
exit "$FAILURES"
