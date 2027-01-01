#!/bin/bash
# Tests for ylvm_rebuild_if_code_changed in lib-yesterday-lvm.sh.
#
#   ./test-rebuild-on-code-change.sh
#
# The API and the dev sites run from a copy of the code inside their images. The nightly refresh
# restarts them but did not rebuild them, so after an update to the checkout they went on running a
# mixture of old and new files. The API stopped compiling that way and stayed down for weeks.
#
# Uses a throwaway git repo and a stub in place of docker.

set -uo pipefail

FAILURES=0
pass() { echo "  ✅ $1"; }
fail() { echo "  ❌ $1"; FAILURES=$((FAILURES + 1)); }
assert_eq() { if [ "$1" = "$2" ]; then pass "$3"; else fail "$3 - wanted [$1], got [$2]"; fi; }

export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.autocrlf GIT_CONFIG_VALUE_0=false
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
export YLVM_COMPOSE_DIR="$TMP"
mkdir -p "$TMP/yesterday/data" "$TMP/iznik-server-go" "$TMP/iznik-nuxt3" "$TMP/docs"

CALLS="$TMP/calls"; BUILD_OK=1
docker() { echo "$*" >> "$CALLS"; [ "$BUILD_OK" = 1 ]; }

# shellcheck source=/dev/null
. "$SCRIPT_DIR/lib-yesterday-lvm.sh"
ylvm_log() { echo "$*" >> "$TMP/log"; }

G() { git -C "$TMP" -c user.name=t -c user.email=t@example.com "$@" >/dev/null 2>&1; }
change() { echo "$RANDOM$RANDOM" > "$TMP/$1"; G add "$1"; G commit -m x; }
run() { : > "$CALLS"; : > "$TMP/log"; ylvm_rebuild_if_code_changed; RC=$?; BUILDS="$(grep -c 'compose build' "$CALLS")"; }

G init; change iznik-server-go/a.go; change iznik-nuxt3/a.vue; change docs/a.md

echo "== rebuild when the code has changed =="
run; assert_eq 1 "$BUILDS" "builds the first time, when nothing is recorded"
assert_eq "compose build apiv2 freegle-dev-local modtools-dev-local" "$(cat "$CALLS")" "builds the containers that hold a copy of the code"
run; assert_eq 0 "$BUILDS" "does not build again when nothing has changed"
change docs/a.md; run; assert_eq 0 "$BUILDS" "a change elsewhere does not build"
change iznik-server-go/a.go; run; assert_eq 1 "$BUILDS" "a change to the API builds"
change iznik-nuxt3/a.vue; run; assert_eq 1 "$BUILDS" "a change to the website builds"

BUILD_OK=0; change iznik-server-go/a.go; run
assert_eq 0 "$RC" "a failed build does not stop the refresh"
grep -q "failed" "$TMP/log" && pass "a failed build is logged" || fail "a failed build is not logged"
BUILD_OK=1; run; assert_eq 1 "$BUILDS" "and it is tried again the next night"

echo "== the nightly refresh =="
order="$(grep -nE '^(ylvm_rebuild_if_code_changed|docker compose up -d)$' "$SCRIPT_DIR/nightly-refresh-lvm.sh" | cut -d: -f2 | tr '\n' ',')"
assert_eq "ylvm_rebuild_if_code_changed,docker compose up -d," "$order" "rebuilds before it starts the containers"

echo
[ "$FAILURES" = 0 ] && echo "All passed." || echo "$FAILURES failed."
exit "$FAILURES"
