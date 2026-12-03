# shellcheck shell=bash
#
# Shared helpers for freegle-maint: configuration, structured logging, the dry-run
# action wrapper, the global lock and kill switch, alerting, and the remote checks
# every profile uses (monit, systemd, apt, reboot, the load balancer).
#
# Rule for every profile: anything that changes state goes through `act`. Plain
# reads go through `rq`. In a dry run `act` prints and does nothing, so a dry run
# runs the real (read-only) preflight and prints every action it would take.

# ---------------------------------------------------------------------------
# Configuration defaults. The env file (MAINT_ENV_FILE) overrides them; it lives
# on the Docker host and is not in git. Nothing here is a secret or an address.
# ---------------------------------------------------------------------------
MAINT_ENV_FILE="${MAINT_ENV_FILE:-/etc/freegle-maint/freegle-maint.env}"
# shellcheck disable=SC1090
[ -f "$MAINT_ENV_FILE" ] && . "$MAINT_ENV_FILE"

MAINT_REPO="${MAINT_REPO:-/var/www/FreegleDocker}"
MAINT_STATE_DIR="${MAINT_STATE_DIR:-/var/lib/freegle-maint}"
MAINT_LOG_DIR="${MAINT_LOG_DIR:-/var/log/freegle-maint}"
MAINT_PAUSE_FILE="${MAINT_PAUSE_FILE:-/etc/freegle-maint/PAUSE}"
# Hosts the timers may run for real. Empty means every scheduled run is a dry run.
MAINT_LIVE_HOSTS="${MAINT_LIVE_HOSTS:-}"
MAINT_ALERT_EMAIL="${MAINT_ALERT_EMAIL:-}"
MAINT_MAIL_DRY_RUN_SUMMARY="${MAINT_MAIL_DRY_RUN_SUMMARY:-1}"
MAINT_SSH_OPTS="${MAINT_SSH_OPTS:--o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=4}"

# Estate. ssh names as in the Docker host's /etc/hosts.
MAINT_DB_NODES="${MAINT_DB_NODES:-db2-internal db3-internal}"
MAINT_DB_ROTATION="${MAINT_DB_ROTATION:-db2-internal db3-internal}"
MAINT_ARBITRATOR="${MAINT_ARBITRATOR:-db1-internal}"
MAINT_LB_HOST="${MAINT_LB_HOST:-ha-internal}"
MAINT_MAIL_HOST="${MAINT_MAIL_HOST:-bulk2-internal}"

# Start windows, HHMM-HHMM, in UTC except the load balancer, which is UK time.
# A run that starts outside its window refuses.
MAINT_WINDOW_DB="${MAINT_WINDOW_DB:-0440-0505}"
MAINT_WINDOW_ARBITRATOR="${MAINT_WINDOW_ARBITRATOR:-0440-0505}"
MAINT_WINDOW_MAIL="${MAINT_WINDOW_MAIL:-0215-0240}"
MAINT_WINDOW_DOCKER="${MAINT_WINDOW_DOCKER:-2335-2355}"
MAINT_WINDOW_LB="${MAINT_WINDOW_LB:-0400-0420}"
MAINT_WINDOW_LB_TZ="${MAINT_WINDOW_LB_TZ:-Europe/London}"
WINDOW_TZ=UTC

# Gates shared by every profile.
MAINT_MIN_GAP_HOURS="${MAINT_MIN_GAP_HOURS:-20}"          # since the last live run on any host
MAINT_DEPLOY_QUIET_MIN="${MAINT_DEPLOY_QUIET_MIN:-360}"   # no deploy activity this recently
MAINT_MIN_ROOT_FREE_GB="${MAINT_MIN_ROOT_FREE_GB:-5}"
MAINT_FORCE_REBOOT_DAYS="${MAINT_FORCE_REBOOT_DAYS:-0}"   # 0 = only reboot when patching needs it
MAINT_REBOOT_PKG_RE="${MAINT_REBOOT_PKG_RE:-^(linux-image|linux-modules|linux-base|libc6|systemd|dbus|libssl3)}"
MAINT_BOOT_TIMEOUT="${MAINT_BOOT_TIMEOUT:-1200}"
MAINT_MONIT_TIMEOUT="${MAINT_MONIT_TIMEOUT:-300}"
# systemd services that may legitimately be running before and not after a reboot.
# freegle-maint: a run started from a unit of its own (a one-off made with systemd-run is
# Type=simple, so it lists as running) must not count that unit, which is gone after a
# Docker host reboot. The timer slots are Type=oneshot and never list as running.
MAINT_SVC_IGNORE_RE="${MAINT_SVC_IGNORE_RE:-^(freegle-maint|apt-|unattended-upgrades|packagekit|fwupd|user@|session-|systemd-|snapd|ua-|ubuntu-advantage|motd|man-db|getty@|serial-getty@|polkit|udisks2|upower|ModemManager|multipathd|cloud-|certbot|e2scrub|logrotate|sysstat-|dpkg-db-backup|phpsessionclean|exim4-base|apport)}"

MAINT_LB_STATS_PORT="${MAINT_LB_STATS_PORT:-1936}"
MAINT_LB_CONFIG="${MAINT_LB_CONFIG:-/etc/haproxy/haproxy.cfg}"

DRY=true
FORCE_REBOOT=false
IGNORE_WINDOW=false
TARGET=""
SLOT=""              # set for timer runs and the Docker-host resume: they report to the Cron Jobs tab
PROFILE=""
PHASE="init"
RUN_ID=""
RUN_DIR=""
LOG_FILE=""
PONR=false           # set before the first change: patches in service count
DRAINED=false        # set when the drain starts: the estate is no longer in its normal shape
COMPLETED=false
HOLDING_LOCK=false
WROTE_ACTIVE=false   # this run wrote the active marker, so it may remove it
RUN_STARTED_EPOCH=$(date -u +%s)

# ---------------------------------------------------------------------------
# Logging. One JSON object per line to stdout (the journal when run by systemd)
# and to $MAINT_LOG_DIR/maint.log; a human line per event to the run's summary.
# ---------------------------------------------------------------------------
jesc() {
  local s=$1
  s=${s//\\/\\\\}; s=${s//\"/\\\"}; s=${s//$'\n'/\\n}; s=${s//$'\t'/\\t}; s=${s//$'\r'/}
  printf '%s' "$s"
}

log() {  # log <level> <message...>
  local lvl=$1; shift
  local msg="$*" ts line
  ts=$(date -u +%FT%TZ)
  line=$(printf '{"ts":"%s","run":"%s","host":"%s","profile":"%s","phase":"%s","level":"%s","dry_run":%s,"msg":"%s"}' \
    "$ts" "$RUN_ID" "$TARGET" "$PROFILE" "$PHASE" "$lvl" "$DRY" "$(jesc "$msg")")
  printf '%s\n' "$line"
  [ -n "$LOG_FILE" ] && printf '%s\n' "$line" >> "$LOG_FILE" 2>/dev/null
  [ -n "$RUN_DIR" ] && printf '%s %-5s %-12s %s\n' "$ts" "$lvl" "$PHASE" "$msg" >> "$RUN_DIR/summary.txt" 2>/dev/null
  return 0
}
info() { log info "$@"; }
warn() { log warn "$@"; }
phase() { PHASE=$1; log info "phase start"; }

# The ledger lists every state change made, with the command that undoes it. It
# is the core of the failure alert: the person reading it knows exactly where the
# run stopped and how to put each change back.
ledger() {  # ledger <what was done> <how to undo>
  [ -n "$RUN_DIR" ] && printf '%s | done: %s | undo: %s\n' "$(date -u +%T)" "$1" "$2" >> "$RUN_DIR/ledger.txt"
}

# ---------------------------------------------------------------------------
# Running commands
# ---------------------------------------------------------------------------
# rq <host> <command>: read-only, runs in dry runs too. host "local" = this machine.
rq() {
  local h=$1; shift
  if [ "$h" = local ]; then
    timeout "${RQ_TIMEOUT:-90}" bash -c "$*"
  else
    # shellcheck disable=SC2086
    timeout "${RQ_TIMEOUT:-90}" ssh $MAINT_SSH_OPTS "$h" "$*"
  fi
}

# act <host> <description> <command>: a state change. Printed, not run, in a dry run.
act() {
  local h=$1 desc=$2; shift 2
  if $DRY; then
    log dry "would [$h] $desc: $*"
    return 0
  fi
  log act "[$h] $desc"
  RQ_TIMEOUT="${ACT_TIMEOUT:-900}" rq "$h" "$@"
}

# ---------------------------------------------------------------------------
# Failure handling, in three cases:
#  - before any change: an abort. The lock is released and the alert says the run
#    was skipped and why.
#  - after patching in service, before any drain: the machine is in its normal
#    shape, so the run stops, releases the lock, and the alert carries the ledger.
#  - after the drain started: the run stops where it is, the lock stays held as
#    FAILED (so no other maintenance starts on top of a half-finished one), and
#    the alert carries the ledger. Nothing tries to push on.
# ---------------------------------------------------------------------------
die() {
  local msg="$*"
  log error "$msg"
  if $DRAINED && ! $DRY; then
    mark_failed "$msg"
    send_alert "FAILED $TARGET in $PHASE" "Maintenance of $TARGET stopped in phase $PHASE: $msg

The run stopped rather than pushing on. Each change it made is in the ledger
below, with the command that undoes it. The lock is held as FAILED, so no other
maintenance runs until a person has looked and run: freegle-maint clear-failed"
    exit 2
  fi
  release_lock
  if $PONR && ! $DRY; then
    send_alert "stopped $TARGET" "Maintenance of $TARGET stopped in phase $PHASE before any drain: $msg
Changes made (patches installed in service) are in the ledger. The machine was
never taken out of service."
  else
    send_alert "skipped $TARGET" "Maintenance of $TARGET did not start: $msg
Nothing was changed."
  fi
  exit 1
}

on_exit() {
  local rc=$?
  # A run that dies without passing through die() (a signal, a bug) after the
  # point of no return leaves its active marker behind on purpose: the next run
  # sees an active marker that nobody holds and refuses, which is the safe outcome.
  if [ $rc -ne 0 ] && $DRAINED && ! $COMPLETED && ! $DRY && [ ! -f "$MAINT_STATE_DIR/FAILED" ]; then
    mark_failed "exited with status $rc in phase $PHASE without completing"
  fi
}

# ---------------------------------------------------------------------------
# Lock, kill switch, failed marker
# ---------------------------------------------------------------------------
# One maintenance at a time across the whole estate. Every run starts on the
# Docker host, so a lock there is global. Two layers:
#  - flock on lock.flock: two processes can never both be inside a run;
#  - the persistent `active` file: survives a crash and the Docker host's own
#    reboot, so a run that never finished blocks the next one.
acquire_lock() {
  mkdir -p "$MAINT_STATE_DIR"
  exec 9>"$MAINT_STATE_DIR/lock.flock"
  flock -n 9 || die "another freegle-maint run holds the lock"
  HOLDING_LOCK=true
  [ -f "$MAINT_STATE_DIR/FAILED" ] && die "a previous run failed and has not been cleared: $(head -c 400 "$MAINT_STATE_DIR/FAILED")"
  if [ -f "$MAINT_STATE_DIR/active" ]; then
    die "an earlier run is still marked active ($(tr '\n' ' ' < "$MAINT_STATE_DIR/active")); it never finished, so it is treated as failed"
  fi
  if ! $DRY; then
    printf 'host=%s\nprofile=%s\nrun=%s\npid=%s\nstarted=%s\n' "$TARGET" "$PROFILE" "$RUN_ID" "$" "$(date -u +%FT%TZ)" > "$MAINT_STATE_DIR/active"
    WROTE_ACTIVE=true
  fi
}

release_lock() {
  $HOLDING_LOCK || return 0
  $WROTE_ACTIVE && rm -f "$MAINT_STATE_DIR/active"
  flock -u 9 2>/dev/null
  HOLDING_LOCK=false
}

mark_failed() {
  mkdir -p "$MAINT_STATE_DIR"
  {
    echo "host=$TARGET run=$RUN_ID phase=$PHASE at=$(date -u +%FT%TZ)"
    echo "reason: $*"
  } > "$MAINT_STATE_DIR/FAILED"
}

check_pause() {
  [ -e "$MAINT_PAUSE_FILE" ] && die "maintenance is paused ($MAINT_PAUSE_FILE: $(head -c 200 "$MAINT_PAUSE_FILE" 2>/dev/null))"
  return 0
}

# Called once, before the first change. Re-checks the kill switch and the
# window, because preflight can take minutes.
point_of_no_return() {
  check_pause
  check_window
  $DRY || PONR=true
  info "preflight passed; changes start"
}

# Called as the drain starts. The last chance for the kill switch and the window
# to stop the run cleanly: after this, a failure leaves the lock held as FAILED.
begin_drain() {
  check_pause
  check_window
  $DRY || DRAINED=true
  info "drain starts"
}

# ---------------------------------------------------------------------------
# Alerting: the same path monit uses, mail through the local MTA to the monit
# alert address (or MAINT_ALERT_EMAIL). Summary and ledger go in the body.
# ---------------------------------------------------------------------------
alert_address() {
  if [ -n "$MAINT_ALERT_EMAIL" ]; then echo "$MAINT_ALERT_EMAIL"; return; fi
  grep -h -E '^[[:space:]]*set alert ' /etc/monit/monitrc /etc/monit/conf.d/* 2>/dev/null | awk '{print $3}' | head -1
}

send_alert() {  # send_alert <subject> <body>
  local subj="[freegle-maint] $1" body=$2 to
  cron_slot "$1" "$body"
  $DRY && [ "$MAINT_MAIL_DRY_RUN_SUMMARY" != 1 ] && return 0
  $DRY && subj="$subj (dry run)"
  to=$(alert_address)
  if [ -z "$to" ] || ! command -v mail >/dev/null 2>&1; then
    log error "no alert address or no mail command; alert not sent: $subj"
    return 0
  fi
  {
    echo "$body"
    echo
    echo "Host: $TARGET   Profile: $PROFILE   Run: $RUN_ID   Dry run: $DRY"
    if [ -n "$RUN_DIR" ] && [ -s "$RUN_DIR/ledger.txt" ]; then echo; echo "== Ledger (state changes, with undo) =="; cat "$RUN_DIR/ledger.txt"; fi
    if [ -n "$RUN_DIR" ] && [ -s "$RUN_DIR/summary.txt" ]; then echo; echo "== Log =="; tail -n 200 "$RUN_DIR/summary.txt"; fi
  } | mail -s "$subj" "$to" || log error "mail command failed for: $subj"
}

# ---------------------------------------------------------------------------
# Cron Jobs tab: timer runs also report to the ModTools SysAdmin Cron Jobs tab
# (cron_job_status), through `artisan cron:record` in batch-prod, as the job
# "freegle-maint <slot>". The tab's name, schedule and overdue interval for each
# slot come from iznik-batch/config/cron_tab.php. A slot that fails or is skipped
# shows as failed there, and one that stops running shows overdue.
# Reporting never fails a run: batch-prod can be down, for one.
# ---------------------------------------------------------------------------
MAINT_CRON_REPORT="${MAINT_CRON_REPORT:-1}"

cron_record() {  # <job> <success|failure> <summary> [artisan options...]; log on stdin
  [ "$MAINT_CRON_REPORT" = 1 ] || return 0
  local job=$1 st=$2 summary=$3; shift 3
  timeout 60 docker exec -i "${MAINT_BATCH_CONTAINER:-freegledocker-batch-prod}" \
    php artisan cron:record "$job" "$st" "$summary" --log-stdin "$@" >/dev/null 2>&1 \
    || { log warn "cron jobs tab: could not record $job"; return 1; }
}

cron_slot() {  # <alert subject> <alert body>
  [ -n "$SLOT" ] || return 0
  local st summary
  case "$1" in "ok "*|"dry run ok "*) st=success;; *) st=failure;; esac
  summary=$(printf '%s' "$2" | head -1 | cut -c1-400)
  $DRY && case "$summary" in "Dry run"*) ;; *) summary="Dry run: $summary";; esac
  { [ -n "$RUN_DIR" ] && tail -n 400 "$RUN_DIR/summary.txt" 2>/dev/null; } \
    | cron_record "freegle-maint $SLOT" "$st" "$summary" --started="@$RUN_STARTED_EPOCH"
}

# ---------------------------------------------------------------------------
# Generic gates
# ---------------------------------------------------------------------------
check_window() {  # uses WINDOW (HHMM-HHMM) in WINDOW_TZ
  $IGNORE_WINDOW && return 0
  local now start end
  now=$((10#$(TZ=$WINDOW_TZ date +%H%M))); start=$((10#${WINDOW%-*})); end=$((10#${WINDOW#*-}))
  if [ "$start" -le "$end" ]; then
    { [ "$now" -ge "$start" ] && [ "$now" -le "$end" ]; } && return 0
  else
    { [ "$now" -ge "$start" ] || [ "$now" -le "$end" ]; } && return 0
  fi
  die "outside the start window $WINDOW $WINDOW_TZ (now $(TZ=$WINDOW_TZ date +%H%M)); --ignore-window overrides for a human run"
}

check_gap() {
  local last now
  [ -f "$MAINT_STATE_DIR/last-live-finish" ] || return 0
  last=$(cat "$MAINT_STATE_DIR/last-live-finish"); now=$(date -u +%s)
  [ $(( now - last )) -ge $(( MAINT_MIN_GAP_HOURS * 3600 )) ] \
    || die "the last live maintenance finished $(( (now - last) / 3600 ))h ago; minimum gap is ${MAINT_MIN_GAP_HOURS}h"
}

# Deploy activity on the Docker host: deploy-prod.sh running, or a deploy log
# written recently.
check_deploy_quiet() {
  local newest age
  pgrep -f 'scripts/deploy-prod\.sh' >/dev/null && die "scripts/deploy-prod.sh is running"
  newest=$(find "$MAINT_REPO/scripts" -maxdepth 1 -name 'deploy-*.log' -printf '%T@\n' 2>/dev/null | sort -n | tail -1)
  if [ -n "$newest" ]; then
    age=$(( $(date -u +%s) - ${newest%.*} ))
    [ "$age" -ge $(( MAINT_DEPLOY_QUIET_MIN * 60 )) ] || die "a deploy log was written $(( age / 60 )) min ago; quiet period is ${MAINT_DEPLOY_QUIET_MIN} min"
  fi
  # A hand-run graceful cycle uses a transient unit of this name for its watcher.
  systemctl is-active --quiet cycle-watch 2>/dev/null && die "a manual graceful cycle is in progress (cycle-watch is active)"
  return 0
}

check_reachable() { rq "$1" true >/dev/null 2>&1 || die "$1 is not reachable over ssh"; }

check_root_disk() {  # <host>
  local free
  free=$(rq "$1" "df -BG --output=avail / | tail -1 | tr -dc 0-9")
  [ -n "$free" ] && [ "$free" -ge "$MAINT_MIN_ROOT_FREE_GB" ] || die "$1: root filesystem has ${free:-?}G free, need $MAINT_MIN_ROOT_FREE_GB"
  info "$1: root filesystem ${free}G free"
}

# ---------------------------------------------------------------------------
# monit. Traps (docs/ops/runbooks/database-node-restart-and-rejoin.md and
# ops/hosts/README.md): an unmonitor or monitor lands on the next poll, so wait
# for it rather than sleeping a fixed time; never `monit reload` in between,
# which reverts to the state file; one batch of commands, not many rapid calls.
# ---------------------------------------------------------------------------
monit_summary() {  # <host> -> lines "name|status"
  rq "$1" "monit summary 2>/dev/null" | sed 's/[│├┌└─┼┬┴┐┘┤]/ /g' | awk '
    $1=="Monit" || $1=="Service" || NF<3 {next}
    { last=NF; if ($(NF-1)=="Remote") last=NF-1
      s=""; for (i=2;i<last;i++) s=s (s==""?"":" ") $i
      print $1 "|" s }'
}

monit_snapshot() {  # <host> <file>
  monit_summary "$1" > "$2"
  [ -s "$2" ] || die "$1: monit summary returned nothing (is the monit daemon running?)"
}

# The services in a snapshot that are not OK, as " name=status", except ones
# parked on purpose (`on reboot laststate`). Empty when all are OK.
monit_not_ok() {  # <host> <snapshot file>
  local bad="" name st held
  while IFS='|' read -r name st; do
    [ "$st" = OK ] && continue
    if [ "$st" = "Not monitored" ]; then
      held=$(rq "$1" "monit status $name 2>/dev/null | grep -c 'on reboot.*laststate'")
      [ "${held:-0}" -ge 1 ] && continue
    fi
    bad="$bad $name=$st"
  done < "$2"
  printf '%s' "$bad"
}

# Every service must be OK, except ones parked on purpose.
monit_all_ok() {  # <host> <snapshot file>
  local bad; bad=$(monit_not_ok "$1" "$2")
  [ -z "$bad" ] || die "$1: monit services not OK:$bad"
  info "$1: monit all OK ($(wc -l < "$2") services)"
}

# After a reboot. Until monit has completed a check cycle it reports the services
# it has not polled yet as "Does not exist" or "Initializing", and its cycle is
# minutes long (two on the load balancer), so one look straight after boot fails
# a healthy host. Poll until every service is OK, and fail only if one is still
# not OK after MAINT_MONIT_TIMEOUT.
monit_settled() {  # <host> <snapshot file>
  local h=$1 f=$2 bad="" deadline=$(( $(date -u +%s) + MAINT_MONIT_TIMEOUT ))
  while :; do
    monit_summary "$h" > "$f"
    if [ -s "$f" ]; then
      bad=$(monit_not_ok "$h" "$f")
      [ -z "$bad" ] && { info "$h: monit all OK ($(wc -l < "$f") services)"; return 0; }
    else
      bad=" (monit summary returned nothing)"
    fi
    [ "$(date -u +%s)" -ge "$deadline" ] && die "$h: monit services not OK ${MAINT_MONIT_TIMEOUT}s after boot:$bad"
    sleep 15
  done
}

# Every service a profile will unmonitor or monitor must exist under that name. A dry run only
# prints those commands, so without this a wrong name first fails after the drain has started.
monit_has() {  # <host> <snapshot file> <svc...>
  local h=$1 f=$2 s missing=""; shift 2
  for s in "$@"; do grep -q "^$s|" "$f" || missing="$missing $s"; done
  [ -z "$missing" ] || die "$h: no monit service named:$missing"
}

# monit answers commands only once its http interface is up, and a host with
# `with start delay` (ops/hosts/README.md) starts it only when the delay is over:
# a `monit monitor` straight after boot is refused with "Cannot connect". Wait for
# the daemon to answer before sending it anything.
monit_ready() {  # <host>
  local h=$1 deadline=$(( $(date -u +%s) + MAINT_MONIT_TIMEOUT ))
  $DRY && return 0
  until [ "$(rq "$h" "monit summary >/dev/null 2>&1 && echo up")" = up ]; do
    [ "$(date -u +%s)" -ge "$deadline" ] && die "$h: the monit daemon did not answer within ${MAINT_MONIT_TIMEOUT}s"
    sleep 10
  done
}

monit_unmonitor() {  # <host> <svc...>
  local h=$1; shift
  monit_ready "$h"
  act "$h" "monit unmonitor $*" "for s in $*; do monit unmonitor \$s; done" || die "$h: monit unmonitor failed"
  ledger "$h: monit unmonitor $*" "ssh $h 'for s in $*; do monit monitor \$s; done'"
  $DRY && return 0
  local i s line pending
  for i in $(seq 1 $(( MAINT_MONIT_TIMEOUT / 10 ))); do
    pending=""
    line=$(monit_summary "$h")
    for s in "$@"; do
      printf '%s\n' "$line" | grep -q "^$s|Not monitored$" || pending="$pending $s"
    done
    [ -z "$pending" ] && { info "$h: not monitored: $*"; return 0; }
    sleep 10
  done
  die "$h: still monitored after ${MAINT_MONIT_TIMEOUT}s:$pending"
}

monit_monitor() {  # <host> <svc...>; waits until each is OK
  local h=$1; shift
  monit_ready "$h"
  act "$h" "monit monitor $*" "for s in $*; do monit monitor \$s; done" || die "$h: monit monitor failed"
  $DRY && return 0
  local i s line pending
  for i in $(seq 1 $(( MAINT_MONIT_TIMEOUT / 10 ))); do
    pending=""
    line=$(monit_summary "$h")
    for s in "$@"; do
      printf '%s\n' "$line" | grep -q "^$s|OK$" || pending="$pending $s"
    done
    [ -z "$pending" ] && { info "$h: monitored and OK: $*"; return 0; }
    sleep 10
  done
  die "$h: not OK after ${MAINT_MONIT_TIMEOUT}s:$pending"
}

# ---------------------------------------------------------------------------
# systemd: what was running before must be running after.
# ---------------------------------------------------------------------------
svc_snapshot() {  # <host> <file>
  rq "$1" "systemctl list-units --type=service --state=running --no-legend --plain | awk '{print \$1}'" \
    | grep -v -E "$MAINT_SVC_IGNORE_RE" | sort > "$2"
  [ -s "$2" ] || die "$1: could not list running services"
}

# A service that is not enabled itself and is started by a socket runs only once
# something connects: ssh.service on Ubuntu 24.04 starts with the first login. It was
# running before because somebody was logged in, and after a reboot it stays down until
# the next login, which on the Docker host (checked locally, not over ssh) may be never
# within the wait. Its socket listening is what "back" means for it. A service that is
# enabled as well as socket-started (docker.service) is still expected to be running.
svc_on_demand() {  # <host> <unit...>; prints those waiting behind an active socket
  [ $# -gt 1 ] || return 0
  local h=$1; shift
  rq "$h" "for u in $*; do
      [ \"\$(systemctl is-enabled \"\$u\" 2>/dev/null)\" = enabled ] && continue
      for s in \$(systemctl show -p TriggeredBy --value \"\$u\"); do
        case \"\$s\" in *.socket) [ \"\$(systemctl is-active \"\$s\")\" = active ] && { echo \"\$u\"; break; };; esac
      done
    done"
}

svc_compare() {  # <host> <before file> [timeout]; waits for missing services
  local h=$1 before=$2 t=${3:-300} i now missing waiting
  for i in $(seq 1 $(( t / 15 ))); do
    now=$(rq "$h" "systemctl list-units --type=service --state=running --no-legend --plain | awk '{print \$1}'" | sort)
    missing=$(comm -23 "$before" <(printf '%s\n' "$now"))
    if [ -n "$missing" ]; then
      # shellcheck disable=SC2086
      waiting=$(svc_on_demand "$h" $missing | sort)
      if [ -n "$waiting" ]; then
        missing=$(comm -23 <(printf '%s\n' "$missing") <(printf '%s\n' "$waiting"))
        [ -z "$missing" ] && info "$h: not running, and started on demand by a listening socket: $(echo "$waiting" | tr '\n' ' ')"
      fi
    fi
    [ -z "$missing" ] && { info "$h: every service running before is running again"; return 0; }
    sleep 15
  done
  die "$h: services running before maintenance and not after: $(echo "$missing" | tr '\n' ' ')"
}

# ---------------------------------------------------------------------------
# apt. Upgrades are installed with service restarts suppressed (needrestart in
# list mode) and with each profile's excluded packages left alone, because a
# package such as Percona or the Docker engine is an operation of its own.
# ---------------------------------------------------------------------------
APT_ENV="DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l NEEDRESTART_SUSPEND=1"
APT_OPTS="-o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold"

# Third-party repository signing keys, as "<keyring>=<vendor key URL>". Vendors rotate
# these keys, and a stale one makes apt-get update fail on that repository, which stops
# the run before it patches anything. A keyring that is not on the host is skipped.
MAINT_APT_KEYS="${MAINT_APT_KEYS:-/usr/share/keyrings/cloud.google.gpg=https://packages.cloud.google.com/apt/doc/apt-key.gpg /usr/share/keyrings/nodesource.gpg=https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key /etc/apt/keyrings/docker.gpg=https://download.docker.com/linux/ubuntu/gpg /etc/apt/keyrings/docker.asc=https://download.docker.com/linux/ubuntu/gpg}"

# The remote script for one key: fetch it into a temporary file in the keyring's own
# format (armored for .asc, binary otherwise), check it holds a public key, and print
# absent, fetch-failed, invalid, current or differs. With install, a differing key
# replaces the keyring and the old one is kept beside it as <keyring>.freegle-maint-prev.
apt_key_script() {  # <keyring> <url> <check|install>
  local ring=$1 url=$2 mode=$3
  cat <<EOF
[ -f '$ring' ] || { echo absent; exit 0; }
t=\$(mktemp); k=\$(mktemp); trap 'rm -f "\$t" "\$k"' EXIT
curl -fsSL --max-time 30 '$url' -o "\$t" || { echo fetch-failed; exit 0; }
if grep -q 'BEGIN PGP PUBLIC KEY BLOCK' "\$t"; then
  case '$ring' in *.asc) cp "\$t" "\$k" ;; *) gpg --dearmor < "\$t" > "\$k" 2>/dev/null ;; esac
else
  case '$ring' in *.asc) echo invalid; exit 0 ;; *) cp "\$t" "\$k" ;; esac
fi
gpg --show-keys --with-colons "\$k" 2>/dev/null | grep -q '^pub' || { echo invalid; exit 0; }
cmp -s "\$k" '$ring' && { echo current; exit 0; }
[ '$mode' = install ] || { echo differs; exit 0; }
cp -a '$ring' '$ring.freegle-maint-prev' && install -m 644 -o root -g root "\$k" '$ring' && echo installed
EOF
}

# Bring each known keyring up to date with its vendor before package lists are refreshed.
# A key that cannot be fetched is reported and left alone: apt-get update then says
# whether it matters.
apt_refresh_keys() {  # <host>
  local h=$1 entry ring url state
  for entry in $MAINT_APT_KEYS; do
    ring=${entry%%=*}; url=${entry#*=}
    state=$(rq "$h" "$(apt_key_script "$ring" "$url" check)" 2>/dev/null)
    case "$state" in
      absent|current) ;;
      differs)
        if act "$h" "refresh apt signing key $ring from $url" "$(apt_key_script "$ring" "$url" install)"; then
          $DRY || ledger "$h: apt signing key $ring refreshed from $url" "mv $ring.freegle-maint-prev $ring"
        else
          warn "$h: could not install the refreshed apt signing key $ring"
        fi ;;
      *) warn "$h: apt signing key $ring not refreshed from $url: ${state:-no answer}" ;;
    esac
  done
}

apt_plan() {  # <host> <exclude-regex> -> sets APT_PKGS, APT_EXCLUDED, APT_REBOOT_LIKELY
  local h=$1 ex=$2 all
  apt_refresh_keys "$h"
  # Package lists: apt-daily refreshes them; the live run refreshes again.
  act "$h" "refresh package lists" "$APT_ENV apt-get $APT_OPTS -qq update" || die "$h: apt-get update failed"
  all=$(rq "$h" "apt-get -s -o Debug::NoLocking=1 --with-new-pkgs upgrade 2>/dev/null | awk '/^Inst /{print \$2}'" | sort -u)
  if [ -n "$ex" ]; then
    APT_PKGS=$(printf '%s\n' "$all" | grep -v -E "$ex" | tr '\n' ' ')
    APT_EXCLUDED=$(printf '%s\n' "$all" | grep -E "$ex" | tr '\n' ' ')
  else
    APT_PKGS=$(printf '%s\n' "$all" | tr '\n' ' '); APT_EXCLUDED=""
  fi
  APT_PKGS=${APT_PKGS%% }; APT_PKGS=${APT_PKGS## }
  APT_REBOOT_LIKELY=false
  printf '%s\n' "$all" | grep -v -E "${ex:-^$}" | grep -q -E "$MAINT_REBOOT_PKG_RE" && APT_REBOOT_LIKELY=true
  info "$h: upgradable: ${APT_PKGS:-none}; held back by policy: ${APT_EXCLUDED:-none}"
}

apt_apply() {  # <host>
  local h=$1
  [ -z "$APT_PKGS" ] && { info "$h: nothing to install"; return 0; }
  # --only-upgrade with the explicit list: excluded packages stay where they are,
  # new dependencies (a new kernel behind its metapackage) are still pulled in.
  ACT_TIMEOUT=1800 act "$h" "install upgrades: $APT_PKGS" \
    "$APT_ENV apt-get $APT_OPTS -y --only-upgrade install $APT_PKGS" || die "$h: apt-get install failed"
  ledger "$h: apt upgraded $APT_PKGS" "none (package upgrades are not rolled back automatically)"
}

reboot_needed() {  # <host> -> sets REBOOT_WHY (empty = not needed)
  local h=$1 rr days
  REBOOT_WHY=""
  rr=$(rq "$h" "[ -f /var/run/reboot-required ] && tr '\n' ' ' < /var/run/reboot-required.pkgs 2>/dev/null; [ -f /var/run/reboot-required ] && echo yes")
  [ -n "$rr" ] && REBOOT_WHY="reboot-required (${rr% yes})"
  $FORCE_REBOOT && REBOOT_WHY="${REBOOT_WHY:+$REBOOT_WHY; }forced by --force-reboot"
  if [ "$MAINT_FORCE_REBOOT_DAYS" -gt 0 ]; then
    days=$(rq "$h" "awk '{print int(\$1/86400)}' /proc/uptime")
    [ "${days:-0}" -ge "$MAINT_FORCE_REBOOT_DAYS" ] && REBOOT_WHY="${REBOOT_WHY:+$REBOOT_WHY; }up ${days} days (cadence $MAINT_FORCE_REBOOT_DAYS)"
  fi
  return 0
}

boot_id() { rq "$1" "cat /proc/sys/kernel/random/boot_id" 2>/dev/null; }

# Reboot a remote host and wait until it answers with a new boot id.
remote_reboot() {  # <host>
  local h=$1 before i now
  before=$(boot_id "$h")
  [ -n "$before" ] || die "$h: cannot read boot id before reboot"
  info "$h: kernel before reboot $(rq "$h" 'uname -r')"
  act "$h" "reboot" "nohup sh -c 'sleep 3; systemctl reboot' >/dev/null 2>&1 &" || die "$h: reboot command failed"
  ledger "$h: rebooted" "none"
  $DRY && return 0
  sleep 30
  for i in $(seq 1 $(( MAINT_BOOT_TIMEOUT / 10 ))); do
    now=$(RQ_TIMEOUT=15 boot_id "$h")
    if [ -n "$now" ] && [ "$now" != "$before" ]; then
      info "$h: back after reboot, kernel $(rq "$h" 'uname -r')"
      return 0
    fi
    sleep 10
  done
  die "$h: did not come back within ${MAINT_BOOT_TIMEOUT}s of the reboot"
}

http_code() {  # <host> <url>
  rq "$1" "curl -s -o /dev/null -w '%{http_code}' --max-time 10 '$2'" 2>/dev/null
}

wait_http() {  # <host> <url> <timeout> <label>
  local h=$1 url=$2 t=$3 label=$4 i c
  $DRY && return 0
  for i in $(seq 1 $(( t / 10 ))); do
    c=$(http_code "$h" "$url"); [ "$c" = 200 ] && { info "$h: $label 200"; return 0; }
    sleep 10
  done
  die "$h: $label did not answer 200 within ${t}s (last ${c:-none})"
}

# ---------------------------------------------------------------------------
# Load balancer (HAProxy on the LB host). The stats password is read from the
# config on that host inside the remote command; it never leaves the host.
# ---------------------------------------------------------------------------
lb_states() {  # <backend> -> lines "server=STATUS"
  rq "$MAINT_LB_HOST" "a=\$(grep -o 'stats auth [^ ]*' $MAINT_LB_CONFIG | awk '{print \$3}' | head -1); \
    curl -s --max-time 10 -u \"\$a\" 'http://127.0.0.1:$MAINT_LB_STATS_PORT/;csv' | \
    awk -F, -v b='$1' '\$1==b && \$2!=\"BACKEND\" && \$2!=\"FRONTEND\" {print \$2\"=\"\$18}'"
}

lb_server_status() {  # <backend> <node short name> -> status of the server whose name starts with it
  lb_states "$1" | awk -F= -v n="$2" 'index($1, n"-")==1 || $1==n {print $2; exit}'
}

wait_lb() {  # <backend> <node short> <UP|DOWN> <timeout>
  local i s
  $DRY && return 0
  for _ in $(seq 1 $(( $4 / 5 ))); do
    s=$(lb_server_status "$1" "$2")
    case "$s" in "$3"*) info "load balancer: $2 in $1 is $s"; return 0;; esac
    sleep 5
  done
  die "load balancer: $2 in $1 is ${s:-unknown}, expected $3"
}

short_name() { echo "${1%%-internal}"; }

# Count API 5xx in Loki on the Docker host over the run, for the summary.
loki_api_5xx() {
  local secs=$(( $(date -u +%s) - RUN_STARTED_EPOCH + 60 ))
  curl -sG --max-time 20 localhost:3100/loki/api/v1/query \
    --data-urlencode "query=sum by (hostname) (count_over_time({source=\"api\", status_code=~\"5..\"}[${secs}s]))" 2>/dev/null \
    | node -e 'let d="";process.stdin.on("data",c=>d+=c).on("end",()=>{try{const j=JSON.parse(d);console.log(j.data.result.map(r=>r.metric.hostname+"="+r.value[1]).join(" ")||"none")}catch(e){console.log("unknown")}})' 2>/dev/null
}

finish_ok() {  # <summary line>
  COMPLETED=true
  if $DRY; then
    info "dry run, nothing was changed. Had it been live: $1"
    release_lock
    send_alert "dry run ok $TARGET" "Dry run: preflight passed and nothing was changed. The actions it would have taken are in the log below. Had it been live: $1"
    return 0
  fi
  info "$1"
  if ! $DRY; then
    date -u +%s > "$MAINT_STATE_DIR/last-live-finish"
    date -u +%FT%TZ > "$MAINT_STATE_DIR/last-ok-$TARGET"
  fi
  release_lock
  send_alert "ok $TARGET" "$1"
}
