#!/usr/bin/env bash
# Tests for fork-pr-ci-approve.sh with a stand-in gh. Run directly.
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
mkdir -p "$T/bin"
A=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
B=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
cat > "$T/bin/gh" <<'SH'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$STUB/gh.log"
path=""; for a in "$@"; do case "$a" in repos/*) path="$a";; esac; done
jqf=""; prev=""; for a in "$@"; do [ "$prev" = "--jq" ] && jqf="$a"; prev="$a"; done
out() { if [ -n "$jqf" ]; then printf '%s' "$1" | jq -r "$jqf"; else printf '%s' "$1"; fi; }
case "$path" in
  */collaborators/*/permission) out "{\"permission\":\"$(cat "$STUB/perm")\"}" ;;
  */compare/master...*) if [ -e "$STUB/nofiles" ]; then out '{"status":"ahead"}'; else out "{\"files\":[$(cat "$STUB/cmpfiles")]}"; fi
    if [ -s "$STUB/pushed" ]; then cp "$STUB/pushed" "$STUB/head"; fi ;;
  */pulls/[0-9]*) out "{\"state\":\"open\",\"base\":{\"ref\":\"master\"},\"head\":{\"sha\":\"$(cat "$STUB/head")\",\"repo\":{\"full_name\":\"someone/fork\"}}}" ;;
  */git/ref/heads/*) exit 1 ;;
  *) echo '{}' ;;
esac
SH
chmod +x "$T/bin/gh"
fail=0
run() { # name perm head files body expect-exit
  rm -f "$T/gh.log"; : > "$T/gh.log"
  printf '%s' "$2" > "$T/perm"; printf '%s' "$3" > "$T/head"; printf '%s' "${CMPFILES:-$4}" > "$T/cmpfiles"
  printf '%s' "${PUSHED:-}" > "$T/pushed"
  rm -f "$T/nofiles"; [ -z "${NOFILES:-}" ] || : > "$T/nofiles"
  STUB="$T" PATH="$T/bin:$PATH" REPO=Freegle/Iznik PR=42 COMMENTER=maint BODY="$5" GITHUB_ENV= \
    bash "$HERE/fork-pr-ci-approve.sh" > /dev/null 2>&1
  code=$?
  if [ "$code" = "$6" ]; then echo "ok   $1"; else echo "FAIL $1 (exit $code, wanted $6)"; fail=1; fi
}
mirrored() { grep -q "git/refs -f ref=refs/heads/ci/pr-42 -f sha=$1" "$T/gh.log"; }
nomirror() { ! grep -q "git/refs" "$T/gh.log"; }
t() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi; }

run "a maintainer naming the head commit starts CI" write "$A" '{"filename":"src/a.go"}' "/run-ci $A" 0
t "  and exactly that commit is mirrored" "mirrored $A"
t "  and its files are read from the commit named" 'grep -q "compare/master...$A" "$T/gh.log"'

run "a push that lands before the comment is not run" write "$B" '{"filename":"src/a.go"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

run "someone without write access is refused" read "$A" '{"filename":"src/a.go"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror
t "  and nothing is posted on the PR" '! grep -q comments "$T/gh.log"'

run "their badly written command gets no reply either" read "$A" '{"filename":"src/a.go"}' "/run-ci please" 1
t "  and nothing is posted on the PR" '! grep -q comments "$T/gh.log"'

run "triage access is refused" triage "$A" '{"filename":"src/a.go"}' "/run-ci $A" 1

run "a short commit id is refused" write "$A" '{"filename":"src/a.go"}' "/run-ci ${A:0:9}" 1
t "  and nothing is mirrored" nomirror

run "a change to CI files is refused" write "$A" '{"filename":"src/a.go"},{"filename":"docker-compose.yml"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

for f in .claude/check-role-literals.sh file-sync.sh rebuild-monitor.sh freegle discourse-frontline/check.sh; do
  run "a change to $f, which CI runs, is refused" write "$A" "{\"filename\":\"$f\"}" "/run-ci $A" 1
  t "  and nothing is mirrored" nomirror
done

run "a change to an ordinary file below the top folder is not refused for its name" write "$A" '{"filename":"iznik-batch/app/a.sh"}' "/run-ci $A" 0

run "a renamed CI file is refused" write "$A" '{"filename":"docs/old.txt","previous_filename":"docker-compose.yml"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

CMPFILES='{"filename":"docker-compose.yml"}' run "the commit named changes CI files the PR's list does not show yet" write "$A" '{"filename":"src/a.go"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

CMPFILES="$(for i in $(seq 300); do printf '{"filename":"src/f%s.go"},' "$i"; done | sed 's/,$//')" \
  run "a commit changing 300 files or more is refused" write "$A" '{"filename":"src/a.go"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

NOFILES=1 run "a comparison with no file list is refused" write "$A" '{"filename":"src/a.go"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

PUSHED="$B" run "a push that lands while the files are read is refused" write "$A" '{"filename":"src/a.go"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

run "an ordinary comment is ignored" write "$A" '{"filename":"src/a.go"}' "Looks good to me" 0
t "  and gh is not called" '[ ! -s "$T/gh.log" ]'

run "a command with extra words is refused" write "$A" '{"filename":"src/a.go"}' "/run-ci $A \$(touch $T/pwned)" 1
t "  and nothing in it ran" '[ ! -e "$T/pwned" ] && nomirror'
exit $fail
