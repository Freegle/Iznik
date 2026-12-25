#!/bin/bash
# Tests for check-discourse-post.sh. Run: bash .claude/check-discourse-post.test.sh
# Each case feeds a synthetic tool_input.command and asserts the exit code.
#   0 = allowed, 2 = blocked.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
HOOK="$SCRIPT_DIR/check-discourse-post.sh"
PASS=0
FAIL=0
export FORUM_FACT_CHECK_FILE="$(mktemp)"
trap 'rm -f "$FORUM_FACT_CHECK_FILE"' EXIT

# Record a text as checked, as somebody who has checked it does.
checked() { echo "$(printf '%s' "$1" | bash "$HOOK" --id) tests" >> "$FORUM_FACT_CHECK_FILE"; }

run_case() {
  local name="$1" want="$2" cmd="$3"
  local got
  jq -n --arg c "$cmd" '{tool_input:{command:$c}}' | bash "$HOOK" >/dev/null 2>&1
  got=$?
  if [ "$got" = "$want" ]; then
    PASS=$((PASS + 1))
    echo "ok   - $name"
  else
    FAIL=$((FAIL + 1))
    echo "FAIL - $name (wanted exit $want, got $got)"
  fi
}

HD="'BODY'"
PLAIN='No. She is only joined to a community when her own post travels there. That is what lets people there write back to her. Taking something from someone else never joins her to anything.'
DENSE='The outbound distance-preference resolution chain consults the member-scoped myPostsMaxDistance key before falling back to browseMaxDistance, deliberately excluding the inbound-only density-band default, so that a band-derived radius cannot propagate into the author-side reach cap enforcement clause.'

# Nobody has tried to prove it wrong yet, so it is refused, however plain it is.
CREATE="$(printf 'cat > /tmp/r.md <<%s\n[quote="X, post:4, topic:1"]\nthe report\n[/quote]\n\n%s\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X POST https://discourse.ilovefreegle.org/posts.json -d @/tmp/p.json\n' "$HD" "$PLAIN")"
run_case "facts: an unchecked reply" 2 "$CREATE"
run_case "facts: an unchecked edit" 2 "$(printf 'cat > /tmp/r.md <<%s\n%s\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X PUT https://discourse.ilovefreegle.org/posts/68528.json -d @/tmp/p.json\n' "$HD" "$PLAIN")"
checked "$PLAIN"
run_case "facts: the same reply once it is checked" 0 "$CREATE"
run_case "facts: one word changed since" 2 "${CREATE/never joins/always joins}"
run_case "facts: only the line breaks changed" 0 "${CREATE/. That is/.
That is}"
LINKED="$PLAIN See https://discourse.ilovefreegle.org/t/rippling-feedback-leaving-groups-request/10157/4 for the thread."
checked "$LINKED"

# What is sent has to be what was checked. These all carry the checked text somewhere and send another.
DIR="$(mktemp -d)"
trap 'rm -rf "$FORUM_FACT_CHECK_FILE" "$DIR"' EXIT
QUOTE='[quote="X, post:4, topic:1"]
the report
[/quote]
'
OTHER='She is joined to every community there is. That is how it has always been.'
jq -n --arg raw "$QUOTE$OTHER" '{topic_id:1, raw:$raw}' > "$DIR/stale.json"
jq -n --arg raw "$QUOTE$PLAIN" '{topic_id:1, raw:$raw}' > "$DIR/good.json"
printf '%s' "$QUOTE$OTHER" > "$DIR/other.md"
HEREDOC="$(printf 'cat > "$SP/r.md" <<%s\n%s\n%s\nBODY' "$HD" "$QUOTE" "$PLAIN")"
JQ='jq -n --rawfile raw "$SP/r.md" '"'"'{topic_id:1, raw:$raw}'"'"' > "$SP/p.json"'
SEND='curl -X POST https://discourse.ilovefreegle.org/posts.json -d @"$SP/p.json"'
run_case "facts: the usual three steps" 0 "$HEREDOC
$JQ
$SEND"
run_case "facts: a file left from an earlier post is sent" 2 "$HEREDOC
curl -X POST https://discourse.ilovefreegle.org/posts.json -d @$DIR/stale.json"
run_case "facts: a file this command does not write, by a variable" 2 "$HEREDOC
$SEND"
run_case "facts: the payload is made from another file" 2 "$HEREDOC
jq -n --rawfile raw $DIR/other.md '{topic_id:1, raw:\$raw}' > \"\$SP/p.json\"
$SEND"
run_case "facts: jq -Rs makes the payload from an old file" 2 "$HEREDOC
jq -Rs '{topic_id:1,raw:.}' $DIR/other.md > \"\$SP/p.json\"
$SEND"
run_case "facts: jq takes the words from cat" 2 "$HEREDOC
jq -n --arg raw \"\$(cat $DIR/other.md)\" --rawfile x \"\$SP/r.md\" '{topic_id:1,raw:\$raw}' > \"\$SP/p.json\"
$SEND"
run_case "facts: a form field read from a file" 2 "$HEREDOC
curl -X POST https://discourse.ilovefreegle.org/posts.json -d topic_id=1 --data-urlencode raw@$DIR/other.md"
run_case "facts: words typed into the command beside a checked heredoc" 2 "$HEREDOC
curl -X POST https://discourse.ilovefreegle.org/posts.json -d '{\"topic_id\":1,\"raw\":\"[quote=x]y[/quote] $OTHER\"}'"
run_case "facts: checked words added to an old file" 2 "$(printf 'cat >> %s <<%s\n%s\nBODY' "$DIR/other.md" "$HD" "$QUOTE$PLAIN")
jq -n --rawfile raw $DIR/other.md '{topic_id:1, raw:\$raw}' > \"\$SP/p.json\"
$SEND"
run_case "facts: something else writes the payload" 2 "$HEREDOC
node make.js > \"\$SP/p.json\"
$SEND"
run_case "facts: the steps as they are really written, with a retry" 0 "SP=/tmp/x
$HEREDOC
KEY=\$(jq -r .k ~/profile.json)
jq -n --rawfile raw \"\$SP/r.md\" '{topic_id:1, reply_to_post_number:2, raw:\$raw}' > \"\$SP/p.json\"
for i in 1 2; do C=\$(curl -s -o \"\$SP/out.json\" -w '%{http_code}' -X POST -H \"Api-Key: \$KEY\" -d @\"\$SP/p.json\" https://discourse.ilovefreegle.org/posts.json); done
jq -r .id \"\$SP/out.json\""
BACK="$(printf 'cat <<%s > "$SP/r.md"\n%s\n%s\nBODY' "$HD" "$QUOTE" "$PLAIN")"
run_case "facts: the file named after the heredoc tag" 0 "$BACK
$JQ
$SEND"
run_case "facts: jq -nc" 0 "$HEREDOC
${JQ/jq -n/jq -nc}
$SEND"
run_case "facts: jq with -n later on" 0 "$HEREDOC
jq --rawfile raw \"\$SP/r.md\" -n '{topic_id:1, raw:\$raw}' > \"\$SP/p.json\"
$SEND"
run_case "facts: jq over two lines, after another jq" 0 "$HEREDOC
KEY=\$(jq -r .k ~/profile.json | cut -d, -f1 | tr -d ' '); jq -n --rawfile raw \"\$SP/r.md\" \\
  '{topic_id:1,
    raw:\$raw}' > \"\$SP/p.json\"
$SEND"
run_case "facts: an old payload piped in" 2 "$HEREDOC
cat $DIR/stale.json | curl -X POST https://discourse.ilovefreegle.org/posts.json -d @-"
run_case "facts: a payload that is not there yet" 2 "$HEREDOC
node make.js
curl -X POST https://discourse.ilovefreegle.org/posts.json -d @$DIR/none.json"
run_case "facts: an old payload, with no space after the flag" 2 "$HEREDOC
curl -X POST https://discourse.ilovefreegle.org/posts.json -d@$DIR/stale.json"
run_case "facts: no sign of what it sends" 2 "$HEREDOC
curl -X POST https://discourse.ilovefreegle.org/posts.json -K $DIR/curl.conf"
run_case "facts: another command writes over the payload jq was making" 2 "$HEREDOC
jq -n --rawfile raw \"\$SP/r.md\" '{raw:\$raw}' | cat $DIR/stale.json > \"\$SP/p.json\"
$SEND"
run_case "facts: the payload is made, then written over" 2 "$HEREDOC
$JQ
cp $DIR/stale.json \"\$SP/p.json\"
$SEND"
run_case "facts: the payload is looked at, sent and removed" 0 "$HEREDOC
$JQ
cat \"\$SP/p.json\"; $SEND; rm -f \"\$SP/p.json\""
run_case "facts: a new topic with its title given to jq" 0 "$HEREDOC
jq -n --arg title 'Button fixed' --rawfile raw \"\$SP/r.md\" '{title:\$title, category:5, raw:\$raw}' > \"\$SP/p.json\"
$SEND"
run_case "facts: the words given to jq, not the title" 2 "$HEREDOC
jq -n --arg raw '$OTHER' --rawfile x \"\$SP/r.md\" '{topic_id:1, raw:\$raw}' > \"\$SP/p.json\"
$SEND"
run_case "facts: a title read from another file" 2 "$HEREDOC
jq -n --arg title \"\$(cat $DIR/other.md)\" --rawfile raw \"\$SP/r.md\" '{title:\$title, raw:\$raw}' > \"\$SP/p.json\"
$SEND"
run_case "facts: the payload is made, then cat writes over it" 2 "$HEREDOC
$JQ
cat $DIR/stale.json > \"\$SP/p.json\"
$SEND"
run_case "facts: the payload is made, then curl saves a post over it" 2 "$HEREDOC
$JQ
curl -s https://discourse.ilovefreegle.org/posts/5.json -o \"\$SP/p.json\"
curl -s -X PUT https://discourse.ilovefreegle.org/posts/5.json -d @\"\$SP/p.json\""
run_case "facts: a file holding the checked text is sent" 0 "curl -X POST https://discourse.ilovefreegle.org/posts.json -d @$DIR/good.json"
run_case "facts: a second heredoc that nobody checked" 2 "$HEREDOC
$(printf 'cat > "$SP/s.md" <<%s\n%s\nBODY' "$HD" "$OTHER")
$JQ
$SEND"
checked "$OTHER"
run_case "facts: two heredocs, each checked" 0 "$HEREDOC
$(printf 'cat > "$SP/s.md" <<%s\n%s\nBODY' "$HD" "$OTHER")
$JQ
$SEND"
run_case "facts: the shell may change an unquoted heredoc" 2 "$(printf 'cat > "$SP/r.md" <<BODY\n%s\n%s\nBODY' "$QUOTE" "$PLAIN")
$JQ
$SEND"
TOPIC='jq -n --rawfile raw "$SP/r.md" '"'"'{"title":"News", raw:$raw}'"'"' > "$SP/p.json"'
run_case "facts: a new topic nobody checked" 2 "$(printf 'cat > "$SP/r.md" <<%s\n%s\nBODY' "$HD" "Everybody is joined to every community from today.")
$TOPIC
$SEND"
run_case "facts: a new topic that was checked" 0 "$(printf 'cat > "$SP/r.md" <<%s\n%s\nBODY' "$HD" "$PLAIN")
$TOPIC
$SEND"
run_case "facts: the id of a payload is the id of its words" 0 "$(checked_id="$(bash "$HOOK" --id < "$DIR/good.json")"; [ "$checked_id" = "$(printf '%s' "$PLAIN" | bash "$HOOK" --id)" ] && echo true || echo "curl -X POST https://discourse.ilovefreegle.org/posts.json -d x")"

# A create with a quote and readable plain prose is fine.
run_case "create: quoted, plain" 0 "$(printf 'cat > /tmp/r.md <<%s\n[quote="X, post:4, topic:1"]\nthe report\n[/quote]\n\n%s\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X POST https://discourse.ilovefreegle.org/posts.json -d @/tmp/p.json\n' "$HD" "$PLAIN")"

# A create with no quote is blocked, as before.
run_case "create: no quote" 2 "$(printf 'cat > /tmp/r.md <<%s\n%s\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X POST https://discourse.ilovefreegle.org/posts.json -d @/tmp/p.json\n' "$HD" "$PLAIN")"

# A create whose prose is dense is blocked even though it is quoted.
run_case "create: quoted but dense" 2 "$(printf 'cat > /tmp/r.md <<%s\n[quote="X, post:4, topic:1"]\nthe report\n[/quote]\n\n%s\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X POST https://discourse.ilovefreegle.org/posts.json -d @/tmp/p.json\n' "$HD" "$DENSE")"

# The quoted block is the other person's words, so a dense QUOTE must not fail my plain reply.
run_case "create: dense quote, plain reply" 0 "$(printf 'cat > /tmp/r.md <<%s\n[quote="X, post:4, topic:1"]\n%s\n[/quote]\n\n%s\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X POST https://discourse.ilovefreegle.org/posts.json -d @/tmp/p.json\n' "$HD" "$DENSE" "$PLAIN")"

# A create with a body flag but no resolvable text blocks rather than passing silently.
run_case "create: unresolvable body" 2 'curl -X POST https://discourse.ilovefreegle.org/posts.json -d @"$SP/payload.json"'

# Edits are checked for prose but carry no quote obligation.
run_case "edit: plain, unquoted" 0 "$(printf 'cat > /tmp/r.md <<%s\n%s\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X PUT https://discourse.ilovefreegle.org/posts/68528.json -d @/tmp/p.json\n' "$HD" "$PLAIN")"
run_case "edit: dense" 2 "$(printf 'cat > /tmp/r.md <<%s\n%s\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X PUT https://discourse.ilovefreegle.org/posts/68528.json -d @/tmp/p.json\n' "$HD" "$DENSE")"

# A link in the reply is not prose either: its slug must not read as a coined compound.
run_case "create: plain reply carrying a link" 0 "$(printf 'cat > /tmp/r.md <<%s\n[quote="X, post:4, topic:1"]\nthe report\n[/quote]\n\n%s See https://discourse.ilovefreegle.org/t/rippling-feedback-leaving-groups-request/10157/4 for the thread.\nBODY\njq -n --rawfile raw /tmp/r.md "{raw:$raw}" > /tmp/p.json\ncurl -X POST https://discourse.ilovefreegle.org/posts.json -d @/tmp/p.json\n' "$HD" "$PLAIN")"

# Reads are untouched.
run_case "read: topic json" 0 'curl -s https://discourse.ilovefreegle.org/t/10157.json -o /tmp/t.json'
run_case "read: post by number" 0 'curl -s https://discourse.ilovefreegle.org/posts/by_number/10157/5.json'

# Nothing to do with Discourse.
run_case "unrelated command" 0 'curl -s https://example.com/posts.json -d @/tmp/p.json'

echo
echo "$PASS passed, $FAIL failed"
[ "$FAIL" = 0 ]
