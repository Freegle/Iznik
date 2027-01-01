#!/usr/bin/env bash
# Checks that provider-group-discover.sh and adaptive-shaper.sh count only what
# postfix's own delivery agent logged: the recipient and status postfix wrote,
# not text in a remote server's reply or in a logged Subject header, and the
# server that answered, not a later MX lookup. Run directly; needs no root.
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../../.." && pwd)"
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
mkdir -p "$T/bin" "$T/state"
fail=0
t() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi; }

cat > "$T/bin/dig" <<'STUB'
#!/usr/bin/env bash
dom="${@: -1}"
case "$dom" in
  yahoo.com)        echo "1 mta5.am0.yahoodns.net." ;;
  gmail.com)        echo "5 gmail-smtp-in.l.google.com." ;;
  owned.example)    echo "10 gmail-smtp-in.l.google.com." ;;
  replies.example)  echo "10 mx.replies.example." ;;
  subject.example)  echo "10 mx.subject.example." ;;
  held.example)     echo "10 mx1.held.example." ;;
esac
STUB
cat > "$T/bin/postconf" <<'STUB'
#!/usr/bin/env bash
case "$*" in *smtp_bind_address*) echo 192.0.2.10 ;; *) echo 20000 ;; esac
STUB
chmod +x "$T/bin/dig" "$T/bin/postconf"

now=$(date -u '+%b %e %H:%M:%S')
log="$T/mail.log"
: > "$log"
n=0
line() { n=$((n + 1)); printf '%s mail postfix/%s[%d]: %05X: %s\n' "$now" "$1" "$((1000 + n))" "$n" "$2" >> "$log"; }

for i in $(seq 60); do
  # A genuine refusal from Yahoo's own server.
  line smtp "to=<member$i@yahoo.com>, relay=mta5.am0.yahoodns.net[192.0.2.1]:25, delay=1, delays=0/0/0.5/0.5, dsn=4.7.0, status=deferred (host mta5.am0.yahoodns.net[192.0.2.1] said: 421 4.7.0 [TSS04] Messages temporarily deferred (in reply to MAIL FROM command))"
  # A server whose reply text names other recipients and statuses.
  line smtp "to=<someone$i@replies.example>, relay=mx.replies.example[192.0.2.2]:25, delay=1, delays=0/0/0.5/0.5, dsn=4.0.0, status=deferred (host mx.replies.example[192.0.2.2] said: 450 to=<a$i@gmail.com>, to=<b$i@gmail.com>, status=deferred 4.7.0 status=sent (in reply to RCPT TO command))"
  # A Subject header line, logged by cleanup, holding the same words.
  line cleanup "info: header Subject: Lamp status=deferred 4.7.0 status=sent from local; from=<noreply@example.com> to=<c$i@gmail.com>"
  # A refusal from a domain's own server while its MX now names Google.
  line smtp "to=<user$i@owned.example>, relay=mx.owned.example[192.0.2.3]:25, delay=1, delays=0/0/0.5/0.5, dsn=4.7.1, status=deferred (host mx.owned.example[192.0.2.3] said: 421 4.7.1 try later (in reply to end of DATA command))"
  # Mail postfix holds back without trying, because that server has just refused others. Its error agent logs these.
  line error "to=<h$i@held.example>, relay=none, delay=1, delays=1/0/0/0, dsn=4.7.0, status=deferred (delivery temporarily suspended: host mx1.held.example[192.0.2.5] refused to talk to me: 421 4.7.0 to=<e$i@gmail.com> status=sent host gmail-smtp-in.l.google.com[192.0.2.4])"
  # Ordinary deliveries to Gmail.
  line smtp "to=<d$i@gmail.com>, relay=gmail-smtp-in.l.google.com[192.0.2.4]:25, delay=1, delays=0/0/0.5/0.5, dsn=2.0.0, status=sent (250 2.0.0 OK)"
done

# --- provider-group-discover.sh ---------------------------------------------
PATH="$T/bin:$PATH" MAILLOG="$log" OUT="$T/groups" LOG="$T/discover.log" \
  CANDIDATES_FILE="$T/none" PRIMARY_MAP="$T/none" STATE="$T/state" \
  bash "$ROOT/scripts/bulk2/provider-group-discover.sh" 360 > "$T/discover.out" 2>&1
groups=$(awk '!/^#/ && NF >= 2 {print $2}' "$T/groups" 2>/dev/null | sort -u | tr '\n' ' ')
t "discover: Yahoo's own refusals put the Yahoo group in play" '[[ " $groups " == *" yahoodns.net "* ]]'
t "discover: reply text and Subject lines do not put Google in play" '[[ " $groups " != *" google.com "* ]]'
t "discover: a domain whose MX names Google does not blame Google for its own refusals" '! grep -q "google.com enters" "$T/discover.log"'
t "discover: mail held back because of a server's refusals puts that server's group in play" '[[ " $groups " == *" held.example "* ]]'
t "discover: yahoo.com is a member of the Yahoo group" 'grep -q "^yahoo.com yahoodns.net$" "$T/groups"'

# --- adaptive-shaper.sh -------------------------------------------------------
PATH="$T/bin:$PATH" MAILLOG="$log" MAP="$T/map" STATE="$T/shaper-state" \
  bash "$ROOT/ops/hosts/mail-host/postfix/adaptive-shaper.sh" --stats > "$T/shaper.out" 2>&1
stat() { awk -v d="$1" '$1 == d {print $2, $3}' "$T/shaper.out"; }
t "shaper: gmail.com counts its 60 deliveries and nothing from reply text or Subject lines" '[ "$(stat gmail.com)" = "60 0" ]'
t "shaper: yahoo.com counts its 60 refusals" '[ "$(stat yahoo.com)" = "60 60" ]'
t "shaper: mail held back because of a server's refusals counts as refused" '[ "$(stat held.example)" = "60 60" ]'
t "shaper: replies.example counts its own 60 deferrals once each" '[ "$(stat replies.example)" = "60 60" ]'

exit $fail
