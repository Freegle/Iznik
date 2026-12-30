#!/usr/bin/env bash
# Tests for fork-pr-ci-approve.sh with a stand-in gh. Run directly.
set -uo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
mkdir -p "$T/bin"
A=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
B=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
BASE=cccccccccccccccccccccccccccccccccccccccc
cat > "$T/bin/gh" <<'SH'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$STUB/gh.log"
path=""; for a in "$@"; do case "$a" in repos/*) path="$a";; esac; done
jqf=""; prev=""; for a in "$@"; do [ "$prev" = "--jq" ] && jqf="$a"; prev="$a"; done
out() { if [ -n "$jqf" ]; then printf '%s' "$1" | jq -r "$jqf"; else printf '%s' "$1"; fi; }
case "$path" in
  */collaborators/*/permission) out "{\"permission\":\"$(cat "$STUB/perm")\"}" ;;
  */pulls/[0-9]*) out "{\"state\":\"open\",\"head\":{\"sha\":\"$(cat "$STUB/head")\",\"repo\":{\"full_name\":\"someone/fork\"}},\"base\":{\"sha\":\"$BASE\"}}" ;;
  */compare/*) out "{\"files\":[$(cat "$STUB/files")]}" ;;
  */git/ref/heads/*) exit 1 ;;
  *) echo '{}' ;;
esac
SH
chmod +x "$T/bin/gh"
fail=0
run() { # name perm head files body expect-exit
  rm -f "$T/gh.log"; : > "$T/gh.log"
  printf '%s' "$2" > "$T/perm"; printf '%s' "$3" > "$T/head"; printf '%s' "$4" > "$T/files"
  STUB="$T" BASE="$BASE" PATH="$T/bin:$PATH" REPO=Freegle/Iznik PR=42 COMMENTER=maint BODY="$5" GITHUB_ENV= \
    bash "$HERE/fork-pr-ci-approve.sh" > /dev/null 2>&1
  code=$?
  if [ "$code" = "$6" ]; then echo "ok   $1"; else echo "FAIL $1 (exit $code, wanted $6)"; fail=1; fi
}
mirrored() { grep -q "git/refs -f ref=refs/heads/ci/pr-42 -f sha=$1" "$T/gh.log"; }
nomirror() { ! grep -q "git/refs" "$T/gh.log"; }
t() { if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi; }

run "a maintainer naming the head commit starts CI" write "$A" '{"filename":"src/a.go"}' "/run-ci $A" 0
t "  and exactly that commit is mirrored" "mirrored $A"

run "a push that lands before the comment is not run" write "$B" '{"filename":"src/a.go"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

run "someone without write access is refused" read "$A" '{"filename":"src/a.go"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

run "triage access is refused" triage "$A" '{"filename":"src/a.go"}' "/run-ci $A" 1

run "a short commit id is refused" write "$A" '{"filename":"src/a.go"}' "/run-ci ${A:0:9}" 1
t "  and nothing is mirrored" nomirror

run "a change to CI files is refused" write "$A" '{"filename":"src/a.go"},{"filename":"docker-compose.yml"}' "/run-ci $A" 1
t "  and nothing is mirrored" nomirror

run "an ordinary comment is ignored" write "$A" '{"filename":"src/a.go"}' "Looks good to me" 0
t "  and gh is not called" '[ ! -s "$T/gh.log" ]'

run "a command with extra words is refused" write "$A" '{"filename":"src/a.go"}' "/run-ci $A \$(touch $T/pwned)" 1
t "  and nothing in it ran" '[ ! -e "$T/pwned" ] && nomirror'
exit $fail
