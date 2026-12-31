#!/usr/bin/env bash
# Checks the limits the load balancer and the uploads host put on clients, in
# haproxy/haproxy.cfg, its template for the live host, frontend-nginx.conf and
# the production tusd command. It reads the files; it does not run haproxy, so
# `haproxy -c` on the host is still the check that the config loads. Run directly.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# Read copies without carriage returns: a Windows checkout has them.
T="$(mktemp -d)"; trap "rm -rf \"$T\"" EXIT
for f in haproxy/haproxy.cfg ops/hosts/haproxy/haproxy.cfg.template frontend-nginx.conf docker-compose.override.edge.yml; do
  mkdir -p "$T/$(dirname "$f")"; tr -d "\r" < "$ROOT/$f" > "$T/$f"
done
CFG="$T/haproxy/haproxy.cfg"
TPL="$T/ops/hosts/haproxy/haproxy.cfg.template"
NGINX="$T/frontend-nginx.conf"
EDGE="$T/docker-compose.override.edge.yml"
fail=0
t() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi; }
# The lines of one section (frontend/backend/listen) of a haproxy file.
section() { awk -v s="$2" '/^[a-z]/ {on = ($0 == s)} on' "$1"; }
has() { section "$1" "$2" | grep -E -- "$3" > /dev/null; }

for f in "$CFG" "$TPL"; do
  n=$(basename "$f")
  t "$n: the per-address table holds IPv6 clients" 'has "$f" "backend per_ip_rates" "stick-table type ipv6 "'
  t "$n: :443 counts an IPv6 client by its /64" 'has "$f" "frontend https_frontend" "track-sc0 src,ipmask\\(32,64\\) table per_ip_rates"'
  t "$n: :8192 counts an IPv6 client by its /64" 'has "$f" "frontend api_server_frontend" "track-sc0 src,ipmask\\(32,64\\) table per_ip_rates"'
  t "$n: no table is keyed on the plain loggedInAs value" '! grep -qE "track-sc1 var\\(txn\\.userid\\)" "$f"'
  t "$n: :443 keys the per-member count on address and member" 'has "$f" "frontend https_frontend" "set-var\\(txn\\.ukey\\) src,ipmask\\(32,64\\),concat\\(_,txn\\.userid\\)" && has "$f" "frontend https_frontend" "track-sc1 var\\(txn\\.ukey\\) table per_user_rates"'
  t "$n: :8192 keys the per-member count on address and member" 'has "$f" "frontend api_server_frontend" "set-var\\(txn\\.ukey\\) src,ipmask\\(32,64\\),concat\\(_,txn\\.userid\\)" && has "$f" "frontend api_server_frontend" "track-sc1 var\\(txn\\.ukey\\) table per_user_rates"'
  t "$n: the per-member table holds the longer key" 'has "$f" "backend per_user_rates" "type string len 64 "'
  t "$n: shortlinks are counted per address" 'has "$f" "frontend https_frontend" "track-sc0 .* if api_path \\|\\| api_host \\|\\| shortlink_host"'
  t "$n: shortlinks get the same delay" 'has "$f" "frontend https_frontend" "lua.rate_check if api_path \\|\\| api_host \\|\\| shortlink_host"'
  t "$n: shortlinks get the same 200 a second cut-off" 'has "$f" "frontend https_frontend" "sc0_http_req_rate gt 200 \\} shortlink_host"'
  t "$n: shortlink_host is declared before it is used" '[ "$(grep -n "acl shortlink_host" "$f" | cut -d: -f1)" -lt "$(grep -n "shortlink_host$" "$f" | head -1 | cut -d: -f1)" ]'
  t "$n: the routing server is counted per address" 'has "$f" "frontend https_frontend" "track-sc2 src,ipmask\\(32,64\\) table per_ip_spatial if spatial_host"'
  t "$n: the routing server refuses above 20 a second from one address" 'has "$f" "frontend https_frontend" "deny deny_status 429 if spatial_host \\{ sc2_http_req_rate gt 20 \\}"'
  t "$n: uploads on :443 are counted per address" 'has "$f" "frontend https_frontend" "track-sc2 src,ipmask\\(32,64\\) table per_ip_uploads if uploader"'
  t "$n: uploads on :443 refuse above 50 a second" 'has "$f" "frontend https_frontend" "deny deny_status 429 if uploader \\{ sc2_http_req_rate gt 50 \\}"'
  t "$n: uploads on :443 refuse above 60 open at once" 'has "$f" "frontend https_frontend" "deny deny_status 429 if uploader \\{ sc2_conn_cur gt 60 \\}"'
  t "$n: uploads on :8080 are counted per address" 'has "$f" "frontend tusd_frontend" "track-sc2 src,ipmask\\(32,64\\) table per_ip_uploads"'
  t "$n: uploads on :8080 refuse above 50 a second" 'has "$f" "frontend tusd_frontend" "deny deny_status 429 if \\{ sc2_http_req_rate gt 50 \\}"'
  t "$n: uploads on :8080 refuse above 60 open at once" 'has "$f" "frontend tusd_frontend" "deny deny_status 429 if \\{ sc2_conn_cur gt 60 \\}"'
  t "$n: the uploads and routing tables hold IPv6 clients" 'has "$f" "backend per_ip_uploads" "stick-table type ipv6 .*conn_cur" && has "$f" "backend per_ip_spatial" "stick-table type ipv6 "'
  t "$n: Netlify's certificate is checked" 'has "$f" "backend modtools_netlify_backend" "^  server netlify modtools-org.netlify.app:443 ssl verify required ca-file /etc/ssl/certs/ca-certificates.crt sni str\\(modtools-org.netlify.app\\) verifyhost modtools-org.netlify.app "'
  t "$n: nothing switches certificate checks off" '! grep -qE "^[^#]*verify none" "$f"'
done

t "the template differs from the dev copy only in addresses and the stats login" \
  '[ -z "$(diff "$CFG" "$TPL" | grep "^>" | grep -v "__")" ]'

srv=$(awk '/server_name uploads.ilovefreegle.org;/ {on = 1} on && /^    }$/ {exit} on' "$NGINX")
t "nginx: an upload body over 50 MB is refused" 'printf "%s" "$srv" | grep -E "^        client_max_body_size 50m;" > /dev/null'
t "nginx: no unlimited body size is left on the uploads host" '! printf "%s" "$srv" | grep -E "client_max_body_size 0;" > /dev/null'
t "nginx: a DELETE is answered 204 without reaching tusd" 'printf "%s" "$srv" | grep -E "if \\(\\\$request_method = DELETE\\) \\{ return 204; \\}" > /dev/null'

cmd=$(awk '/^  tusd:/ {on = 1} on && /^    command:/ {print; exit}' "$EDGE")
t "tusd (production): refuses an upload over 50 MB" '[[ "$cmd" == *" -max-size=52428800"* ]]'
t "tusd (production): never deletes an upload on request" '[[ "$cmd" == *" -disable-termination"* ]]'
exit $fail
