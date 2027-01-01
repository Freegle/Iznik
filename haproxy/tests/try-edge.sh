#!/usr/bin/env bash
# Runs haproxy.cfg, frontend-nginx.conf and the production tusd command together in throwaway containers, and
# checks the limits they put on clients. Run it before copying haproxy.cfg to the load balancer. Needs Docker.
# With --netlify it also asks Netlify for the ModTools front page, with the certificate checked.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
NET=freegle-try-edge; P=10.213.77; HAP=$P.10; WEB=$P.12; STUB=$P.13
W="$(mktemp -d)"; fail=0
clean() { docker rm -f $NET-hap $NET-web $NET-tus $NET-stub > /dev/null 2>&1; docker network rm $NET > /dev/null 2>&1; }
trap 'clean; rm -rf "$W"' EXIT; clean
is() { if [[ "$2" == $3 ]]; then echo "ok   $1"; else echo "FAIL $1: got '$2', expected '$3'"; fail=1; fi; }

# The real files, with a certificate of our own and the servers' addresses swapped for these containers.
mkdir -p "$W/hap" "$W/web"
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=try.example.com -keyout "$W/k.pem" -out "$W/c.pem" 2> /dev/null
for f in try api.ilovefreegle.org uploads.ilovefreegle.org; do cat "$W/c.pem" "$W/k.pem" > "$W/hap/$f.pem"; done
echo /etc/haproxy/try.pem > "$W/hap/haproxy.crtlist"
tr -d '\r' < "$ROOT/haproxy/haproxy.cfg" | sed -E "s/^(  server .*) [0-9.]+:8180 send-proxy/\1 $WEB:80 send-proxy/; s/^(  server .*) [0-9.]+:8188/\1 $WEB:8080/
  s/^(  server .*) [0-9.]+:(8192|8196|8083)/\1 $STUB:80/; s/^  (uid|gid) .*//; s/^  daemon/  stats socket \/tmp\/try.sock mode 666 level admin/; s/resolve-prefer ipv6/resolve-prefer ipv4/" > "$W/hap/haproxy.cfg"
tr -d '\r' < "$ROOT/frontend-nginx.conf" | sed "s#\${IMAGE_STORE_PUBLIC_URL}#http://$STUB/#g" > "$W/web/nginx.conf"
chmod -R a+rX "$W"
TUS=$(tr -d '\r' < "$ROOT/docker-compose.override.edge.yml" | sed -n 's/^ *command: \(-upload-dir=.*\)/\1/p')

docker network create --subnet $P.0/24 $NET > /dev/null || exit 1
# Stands in for the API: /apiv2/as-a-moderator answers as the API does for somebody signed in as one.
echo 'server { listen 80; location / { return 404; } location = /apiv2/as-a-moderator { add_header X-User-Role Moderator; return 200 "ok"; } }' > "$W/stub.conf"; chmod a+r "$W/stub.conf"
docker run -d --name $NET-stub --network $NET --ip $STUB -v "$W/stub.conf:/etc/nginx/conf.d/default.conf:ro" nginx:1.27-alpine > /dev/null
# shellcheck disable=SC2086
docker run -d --name $NET-tus --network $NET --network-alias tusd tusproject/tusd:v2.4.0 $TUS > /dev/null
docker run -d --name $NET-web --network $NET --ip $WEB -v "$W/web/nginx.conf:/etc/nginx/nginx.conf:ro" nginx:1.27-alpine > /dev/null
docker run -d --name $NET-hap --network $NET --ip $HAP --user root -v "$W/hap:/etc/haproxy:ro" haproxy:2.4 haproxy -db -f /etc/haproxy/haproxy.cfg > /dev/null
sleep 4
is "the live host's template is the same file" "$(diff <(tr -d '\r' < "$ROOT/haproxy/haproxy.cfg") <(tr -d '\r' < "$ROOT/ops/hosts/haproxy/haproxy.cfg.template") | grep '^>' | grep -v __)" ""
is "haproxy.cfg loads without a warning" "$(docker exec $NET-hap haproxy -c -f /etc/haproxy/haproxy.cfg 2>&1 | grep -vE 'NOTICE|^$' | tr '\n' ' ')" "Configuration file is valid "

R=(); for h in uploads.ilovefreegle.org api.ilovefreegle.org spatial.ilovefreegle.org freegle.in modtools.org; do R+=(--resolve "$h:443:$HAP"); done; R+=(--resolve "uploads.ilovefreegle.org:8080:$HAP")
get() { curl -sk -m 15 "${R[@]}" -o "$W/out" -w '%{http_code}' "$@"; }
TUSH=(-H 'Tus-Resumable: 1.0.0'); U=https://uploads.ilovefreegle.org
F=$(curl -sk -m 15 "${R[@]}" -D - -o /dev/null -X POST "${TUSH[@]}" -H 'Upload-Length: 11' $U/ | tr -d '\r' | sed -n 's/^[Ll]ocation: //p')
is "an upload starts" "$F" "$U/*"
is "taking a photo away while it goes up is answered quietly" "$(get -X DELETE "${TUSH[@]}" "$F")" 204
is "the upload can still finish" "$(get -X PATCH "${TUSH[@]}" -H 'Upload-Offset: 0' -H 'Content-Type: application/offset+octet-stream' --data-binary 'hello world' "$F")" 204
is "a finished upload is not deleted on request" "$(get -X DELETE "${TUSH[@]}" "$F") $(get "$F") $(cat "$W/out")" "204 200 hello world"
is "an upload over 50 MB is refused" "$(get -X POST "${TUSH[@]}" -H 'Upload-Length: 60000000' $U/)" 413
is "an upload just under 50 MB is not" "$(get -X POST "${TUSH[@]}" -H 'Upload-Length: 52000000' $U/)" 201

# How many of a burst of requests are refused.
burst() { seq 1 "$2" | xargs -P "$2" -I{} curl -sk -m 15 "${R[@]}" -o /dev/null -w '%{http_code}\n' "${@:3}" "$1" | grep -c '^429$'; sleep 2; }
UP=(-X POST "${TUSH[@]}" -H 'Upload-Length: 11')
is "40 upload requests at once are let through" "$(burst $U/ 40 "${UP[@]}")" 0
is "150 upload requests at once are not all let through" "$(burst $U/ 150 "${UP[@]}")" "[1-9]*"
is "200 photo fetches at once are let through" "$(burst "$F" 200)" 0
is "and on :8080, where the image cache fetches them" "$(burst "${F/.org\//.org:8080/}" 200)" 0
is "40 drive time requests at once are let through" "$(burst https://spatial.ilovefreegle.org/ 40)" 0
is "200 drive time requests at once are not all let through" "$(burst https://spatial.ilovefreegle.org/ 200)" "[1-9]*"

# A page that asks the API for 40 things at once is not made to wait.
S=$(date +%s%N); curl -skZ --parallel-max 40 -m 15 "${R[@]}" -o /dev/null "https://api.ilovefreegle.org/apiv2/x?n=[1-40]"
is "40 API requests at once are answered within a second" "$(( ($(date +%s%N) - S) / 1000000000 ))" 0; sleep 2

# Pictures have a count of their own: a page or an email asks for dozens, and a mail service for hundreds.
A=https://api.ilovefreegle.org
is "300 name pictures at once are let through" "$(burst $A/avatar/Robin.png 300)" 0
is "300 pictures from emails at once are let through" "$(burst $A/e/d/i/x 300)" 0
is "300 other API requests at once are not all let through" "$(burst "$A/apiv2/x" 300)" "[1-9]*"
# One client can ask for thousands over a few connections, faster than separate ones can start.
is "3,000 pictures from one client are not all let through" "$(curl -skZ --parallel-max 300 -m 30 "${R[@]}" -o /dev/null -w '%{http_code}\n' "$A/avatar/[1-3000].png" 2> /dev/null | grep -c '^429$'; sleep 2)" "[1-9]*"
seq 1 150 | xargs -P 150 -I{} curl -sk -m 15 "${R[@]}" -o /dev/null $A/avatar/Robin.png & is "150 pictures leave room for 120 other requests" "$(burst "$A/apiv2/x" 120)" 0; wait

# A moderator's page can make several hundred requests. The API says when it has answered one.
is "a moderator is answered" "$(get $A/apiv2/as-a-moderator)" 200
is "after that 300 API requests at once from the same address are let through" "$(burst "$A/apiv2/x" 300)" 0
docker exec $NET-stub sh -c "seq 1 300 | xargs -P 300 -I{} curl -sk -m 15 -o /dev/null -w '%{http_code}\n' --resolve api.ilovefreegle.org:443:$HAP $A/apiv2/x" > "$W/other"
is "but not from another address" "$(grep -c '^429$' "$W/other")" "[1-9]*"

# Two addresses that give the same member id are counted apart, and an IPv6 address by its /64.
get "https://api.ilovefreegle.org/api/x?loggedInAs=123" > /dev/null; get https://freegle.in/abc > /dev/null
docker exec $NET-stub curl -sk -o /dev/null --resolve "api.ilovefreegle.org:443:$HAP" "https://api.ilovefreegle.org/api/x?loggedInAs=123"
docker run --rm --network container:$NET-hap nginx:1.27-alpine curl -sk -o /dev/null --resolve 'api.ilovefreegle.org:443:[::1]' https://api.ilovefreegle.org/api/x
keys() { docker exec $NET-hap perl -MIO::Socket::UNIX -e 'my $s = IO::Socket::UNIX->new("/tmp/try.sock"); print $s "show table '"$1"'\n"; $s->shutdown(1); while (<$s>) { print "$1 " if /key=(\S+)/ }'; }
is "a member id is counted for each address" "$(keys per_user_rates | tr ' ' '\n' | grep -c '_123$')" 2
is "IPv6 clients are counted" " $(keys per_ip_rates)" "* :: *"

if [ "${1:-}" = --netlify ]; then
  is "ModTools comes from Netlify with its certificate checked" "$(get https://modtools.org/)" 200
  sed -i 's/sni str(modtools-org.netlify.app)/sni str(modtools-org.wrong.example.com)/' "$W/hap/haproxy.cfg"; docker restart -t 1 $NET-hap > /dev/null; sleep 3
  is "and not from a server whose certificate has another name" "$(get https://modtools.org/)" 503
fi
exit $fail
