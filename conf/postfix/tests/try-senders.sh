#!/usr/bin/env bash
# Checks that the mail server sees the real address of whoever connects, over IPv4 and over IPv6, as it is set up on
# the production Docker host. It builds the image here and runs it in a Docker of its own, on the networks the
# production compose files give it, then connects from another container. Needs Docker, and touches nothing else.
# usage: try-senders.sh [docker version of the production host]
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"; VERSION="${1:-29.10.0}"
N=freegle-try-senders; HOST4=10.219.7.2; HOST6=fd2f:7a::2; OUT4=10.219.7.9; OUT6=fd2f:7a::9
T="$(mktemp -d)"; fail=0
clean() { docker rm -f $N-host $N-outside $N-plain > /dev/null 2>&1; docker network rm $N > /dev/null 2>&1; docker rmi -f $N > /dev/null 2>&1; }
trap 'clean; rm -rf "$T"' EXIT; clean
is() { if [[ "$2" == $3 ]]; then echo "ok   $1"; else echo "FAIL $1: got '$2', expected '$3'"; fail=1; fi; }

# Which networks the mail server is on in production, and which of them have IPv6.
if docker compose version > /dev/null 2>&1; then compose() { docker compose "$@"; }; else compose() { docker-compose "$@"; }; fi
(cd "$ROOT" && COMPOSE_PROJECT_NAME=x COMPOSE_PROFILES=mail compose --env-file /dev/null -f docker-compose.yml \
  -f docker-compose.override.batchprod.yml config --format json 2> /dev/null) > "$T/config.json" || exit 1
NETS=$(node -e '
  const c = JSON.parse(require("fs").readFileSync(process.argv[1]))
  for (const n of Object.keys(c.services.postfix.networks || { default: 1 })) console.log(n + " " + (c.networks[n]?.enable_ipv6 ? "--ipv6" : ""))
' "$T/config.json")

mkdir "$T/image"
for f in Dockerfile main.cf master.cf transport freegle-mail-handler; do tr -d '\r' < "$ROOT/conf/postfix/$f" > "$T/image/$f"; done
docker build -q -t $N "$T/image" > /dev/null || exit 1
docker network create --ipv6 --subnet 10.219.7.0/24 --subnet fd2f:7a::/64 $N > /dev/null || exit 1
docker run -d --privileged --name $N-host --network $N --ip $HOST4 --ip6 $HOST6 -e DOCKER_TLS_CERTDIR= "docker:$VERSION-dind" > /dev/null || exit 1
docker run -d --name $N-outside --network $N --ip $OUT4 --ip6 $OUT6 --entrypoint sleep $N 600 > /dev/null
inside() { docker exec "$N-host" docker "$@"; }
for _ in $(seq 60); do inside info > /dev/null 2>&1 && break; sleep 1; done
docker save $N | docker exec -i "$N-host" docker load -q > /dev/null || exit 1

while read -r net ipv6; do inside network create $ipv6 "$net-net" > /dev/null < /dev/null; done <<< "$NETS"
inside create --name mail --network "$(head -1 <<< "$NETS" | cut -d' ' -f1)-net" -p 25:25 $N > /dev/null
tail -n +2 <<< "$NETS" | while read -r net _; do [ -n "$net" ] && inside network connect "$net-net" mail < /dev/null; done
inside start mail > /dev/null; sleep 4

# Ask for a relay to somebody else's domain, which is refused, so that nothing is ever sent on.
cat > "$T/talk.sh" <<'TALK'
exec 3<> "/dev/tcp/$1/25"; read -r -u 3 -t 8 _
for c in 'EHLO outside.example.com' 'MAIL FROM:<robin@example.com>' 'RCPT TO:<sam@example.org>' QUIT; do printf '%s\r\n' "$c" >&3; sleep 0.4; done
timeout 3 cat <&3
TALK
talk() { docker exec -i "$N-outside" bash -s "$1" < "$T/talk.sh" 2> /dev/null | tr -d '\r'; }
A4=$(talk $HOST4); A6=$(talk $HOST6); sleep 1
seen() { inside logs mail 2>&1 | grep -oE 'postfix/smtpd\[[0-9]+\]: connect from [^ ]+' | sed -E 's/.*\[([^]]*)\]$/\1/' | sed -n "$1p"; }
is "over IPv4 the mail server answers" "$(grep -c '^250' <<< "$A4")" "[1-9]*"
is "over IPv4 it sees the sender's own address" "$(seen 1)" "$OUT4"
is "over IPv6 the mail server answers" "$(grep -c '^250' <<< "$A6")" "[1-9]*"
is "over IPv6 it sees the sender's own address" "$(seen 2)" "$OUT6"
is "it relays for neither" "$(printf '%s\n%s\n' "$A4" "$A6" | grep -c 'Relay access denied')" 2

docker run -d --name $N-plain --network bridge $N > /dev/null; sleep 4
is "it also starts on a network without IPv6" "$(docker exec "$N-plain" sh -c 'nc -w 3 127.0.0.1 25 < /dev/null' | cut -c1-3)" 220
exit $fail
