#!/bin/bash
# Nightly refresh for the LVM fast-switch system. Replaces the old wipe-and-
# extract path in restore-backup.sh once cutover-to-lvm.sh has run. Applies the
# latest full backup onto the live datadir IN PLACE (rsync --inplace) and takes
# a fresh dated snapshot, so day-to-day storage stays small and every recent day
# remains instantly switchable via switch-backup.sh.
#
#   sudo ./nightly-refresh-lvm.sh            # refresh to the latest backup
#   sudo ./nightly-refresh-lvm.sh 20260530   # refresh to a specific date
#
# Containers are rebuilt only when the checkout's code has changed since the last
# build; otherwise this just refreshes the datadir. Brief percona downtime during
# the rsync + restart (minutes, since only changed blocks are written).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib-yesterday-lvm.sh
source "$SCRIPT_DIR/lib-yesterday-lvm.sh"

[ "$(id -u)" -eq 0 ] || ylvm_die "Run as root (sudo)."
cd "$YLVM_COMPOSE_DIR"
PROJECT="$(ylvm_project_name)"
STATE_FILE="$YLVM_COMPOSE_DIR/yesterday/data/current-backup.json"

# Determine target date (arg, else newest in bucket).
DATE8="${1:-}"
if [ -z "$DATE8" ]; then
    DATE8="$(gcloud storage ls "$YLVM_BUCKET/iznik-*.xbstream" 2>/dev/null \
        | sed -E 's#.*/iznik-([0-9]{4})-([0-9]{2})-([0-9]{2})-.*#\1\2\3#' \
        | grep -E '^[0-9]{8}$' | sort -u | tail -1)"
fi
[ -n "$DATE8" ] || ylvm_die "Could not determine a backup date"

# On any failure, record it in restore-status.json — otherwise the API's job
# for this date stays "starting" forever and blocks every later nightly load
# (this wedged the system from 2026-07-16 after a transient GCS read error).
trap 'rc=$?; ylvm_heartbeat_stop; if [ $rc -ne 0 ]; then ylvm_set_restore_status "failed" "Refresh to $DATE8 failed (exit $rc)" "$DATE8"; fi' EXIT

# Skip if already current and snapshot exists.
CURRENT="$(jq -r '.date // ""' "$STATE_FILE" 2>/dev/null || echo)"
if [ "$DATE8" = "$CURRENT" ] && lvs "$YLVM_VG/${YLVM_SNAP_PREFIX}${DATE8}" >/dev/null 2>&1; then
    ylvm_log "Already on latest backup $DATE8 with snapshot present — nothing to do."
    exit 0
fi

mountpoint -q "$YLVM_ACTIVE_MNT" || ylvm_die "$YLVM_ACTIVE_MNT not mounted — run setup-lvm-thin.sh"
mountpoint -q "$YLVM_STAGE_MNT"  || ylvm_die "$YLVM_STAGE_MNT not mounted — run setup-lvm-thin.sh"

ylvm_log "===== Nightly LVM refresh -> $DATE8 (was: ${CURRENT:-none}) ====="
ylvm_phase "Refreshing to latest backup $DATE8…" "$DATE8"

# 0. Make room before we need it, and refuse to start if there isn't enough.
#    Staging and the in-place apply both write into the same thin pool, and a
#    pool that runs out mid-apply stalls into out-of-data-space mode rather
#    than returning an error anyone can see: the 7-9 Aug 2026 restores each
#    polled at 0% for four hours and died on ENOSPC. Reclaim first, then check.
ylvm_prune_snapshots
ylvm_require_pool_headroom

# 1. Prepare the full backup in staging (percona still serving the current day).
ylvm_phase "Downloading and preparing backup $DATE8…" "$DATE8"
ylvm_prepare_to_stage "$DATE8"

# 2. Stop percona so the active datadir is quiescent for the in-place apply.
ylvm_log "Stopping percona for in-place apply ..."
docker compose stop percona || true

# 3. Apply changed blocks onto active, snapshot, prune. This is the longest phase
#    on a full backup - well past the API's staleness window on its own, which is
#    why the heartbeat exists.
ylvm_phase "Applying backup $DATE8 to the live database…" "$DATE8"
ylvm_apply_stage_to_active
ylvm_snapshot_active "$DATE8"
ylvm_prune_snapshots

# 4. Restart percona on the refreshed datadir, resetting the root password
#    (the refreshed datadir carries the production password from the backup).
ylvm_reset_root_password "${YLVM_DB_PASSWORD:-iznik}"

# 5. Clear stale cache + record state.
docker compose exec -T redis redis-cli FLUSHALL >/dev/null 2>&1 || true
"$SCRIPT_DIR/set-current-backup.sh" "$DATE8" 2>/dev/null || true
ylvm_heartbeat_stop
ylvm_set_restore_status "completed" "Refreshed to backup $DATE8" "$DATE8"

# 6. Ensure the rest of the stack is up, on the code in the checkout.
ylvm_rebuild_if_code_changed
docker compose up -d

echo
ylvm_log "✅ Nightly refresh complete — now on $DATE8"
ylvm_log "   Switchable days: $(ylvm_list_snapshots | tr '\n' ' ')"
