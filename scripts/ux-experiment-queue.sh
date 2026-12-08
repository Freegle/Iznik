#!/bin/bash
# UX experiment queue. Runs hourly from /etc/cron.d/ux-experiment-queue on the batch host, where it
# is installed as /opt/ux-experiment-queue/start-next.sh (copy this file there to change it).
# docs/developers/reference/ux-experiments.md, "Starting several in turn".
#
# Eight browser experiments were created as drafts on production on 2026-12-08. Five experiments can run at once and
# one per funnel, so they cannot all start together. Every hour this tries `ux:experiment start`
# for each one that is still a draft, in the order below. `start` itself refuses when the limits
# are reached, when the funnel is busy, or when a day of the funnel could not show the effect; a
# refusal is logged (once per change of wording) and tried again next hour.
#
# The second experiment of a funnel waits while the first is running or adopted: an adopted change is
# served to nine members in ten until its cleanup is recorded, and a second change on the same steps
# would be measured against that, not against the site as it was.
#
# It only ever starts a DRAFT. It never restarts an experiment that has run, never stops one and
# never creates one. When no draft is left, or after 2026-12-31, it removes its own cron file.
#
# Log: /var/log/ux-experiment-queue.log     Stop it: rm /etc/cron.d/ux-experiment-queue
# Order: plans/active/2026-10-14-automated-ux-experiments.md ranks the first five; the second
# experiment of a funnel follows the first.
set -u
QUEUE="join-name-optional give-skip-options-screen ask-photos-carry-on outcome-taker-preselect reply-collect-chips ask-description-optional mobile-web-app-interstitial rate-on-return"
DIR=${UXQ_DIR:-/opt/ux-experiment-queue}
LOG=${UXQ_LOG:-/var/log/ux-experiment-queue.log}
CRON=${UXQ_CRON:-/etc/cron.d/ux-experiment-queue}
EXPIRES=20261231

# The experiment that has to be out of the way first, for the second one on a funnel.
first_on_funnel() {
  case "$1" in
    ask-description-optional) echo ask-photos-carry-on ;;
    mobile-web-app-interstitial) echo give-skip-options-screen ;;
    rate-on-return) echo outcome-taker-preselect ;;
  esac
}

exec 9>"$DIR/lock"
flock -n 9 || exit 0
say() { echo "$(date -u +%FT%TZ) $*" >> "$LOG"; }

if [ "$(date -u +%Y%m%d)" -gt "$EXPIRES" ]; then
  say "past $EXPIRES with drafts left; removing the cron file. Drafts stay drafts."
  rm -f "$CRON"
  exit 0
fi

C=$(docker ps --format '{{.Names}}' | grep -E 'batch-prod$' | head -1)
if [ -z "$C" ]; then
  say "no batch-prod container running; nothing tried"
  exit 0
fi

LIST=$(docker exec "$C" php artisan ux:experiment list 2>&1)
if ! echo "$LIST" | grep -qE "^\\| id +\\| funnel"; then
  say "could not read the list of experiments; nothing tried: $(echo "$LIST" | tail -1 | cut -c1-200)"
  exit 0
fi
status_of() { echo "$LIST" | awk -F'|' -v n="$1" '{ name=$4; st=$5; gsub(/ /,"",name); gsub(/ /,"",st); if (name==n) { print st; exit } }'; }

if [ "${DRY:-}" = "1" ]; then
  for name in $QUEUE; do echo "$name: $(status_of "$name")"; done
  exit 0
fi

drafts=0
unknown=0
for name in $QUEUE; do
  st=$(status_of "$name")
  if [ -z "$st" ]; then
    say "$name: not in the list of experiments; left alone"
    unknown=1
    continue
  fi
  [ "$st" = "draft" ] || continue
  drafts=$((drafts + 1))
  first=$(first_on_funnel "$name")
  if [ -n "$first" ]; then
    fst=$(status_of "$first")
    if [ "$fst" = "running" ] || [ "$fst" = "adopted" ]; then
      out="waiting for $first on the same funnel, which is $fst"
      if [ "$(cat "$DIR/last.$name" 2>/dev/null)" != "$out" ]; then
        say "$name not started: $out"
        echo "$out" > "$DIR/last.$name"
      fi
      continue
    fi
  fi
  out=$(docker exec "$C" php artisan ux:experiment start "$name" 2>&1 | tail -3 | tr '\n' ' ' | cut -c1-600)
  if echo "$out" | grep -q "running, ends"; then
    say "STARTED $out"
    drafts=$((drafts - 1))
    rm -f "$DIR/last.$name"
  else
    # Say a refusal once, and again only when its wording changes.
    if [ "$(cat "$DIR/last.$name" 2>/dev/null)" != "$out" ]; then
      say "$name not started: $out"
      echo "$out" > "$DIR/last.$name"
    fi
  fi
done

if [ "$drafts" -eq 0 ] && [ "$unknown" -eq 0 ]; then
  say "no drafts left in the queue; removing the cron file"
  rm -f "$CRON"
fi
exit 0
