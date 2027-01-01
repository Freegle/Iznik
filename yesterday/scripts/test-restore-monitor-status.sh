#!/bin/bash
# Tests what restore-monitor.sh writes to restore-status.json when a restore fails.
#
#   ./test-restore-monitor-status.sh
#
# Runs against a temp directory. Needs jq.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
FAILURES=0
check() { if [ "$1" = "$2" ]; then echo "  ✅ $3"; else echo "  ❌ $3 — wanted [$1], got [$2]"; FAILURES=$((FAILURES + 1)); fi; }

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# The script watches for ever once it starts, so take the one function from it.
eval "$(sed -n '/^write_failed_status() {/,/^EOF$/p' "$SCRIPT_DIR/restore-monitor.sh"; echo '}')"
TRIGGER_DIR="$TMP"
STATUS="$TMP/restore-status.json"

write_failed_status 20261201 7
check failed "$(jq -r .status "$STATUS")" "a failed restore is recorded as failed"
check 20261201 "$(jq -r .backupDate "$STATUS")" "with its date"
check "Restore for 20261201 failed with exit code 7" "$(jq -r .message "$STATUS")" "and its exit code"

write_failed_status '20261201","status":"preparing","message":"<b>hello</b>","x":"' invalid-date
check failed "$(jq -r .status "$STATUS")" "a trigger that is not a date is recorded as failed"
check 5 "$(jq 'keys | length' "$STATUS")" "with the usual five fields"
check invalid "$(jq -r .backupDate "$STATUS")" "and its text is not repeated"
check 0 "$(grep -c hello "$STATUS")" "anywhere in the file"

[ "$FAILURES" -eq 0 ] || { echo "$FAILURES failed"; exit 1; }
echo "all passed"
