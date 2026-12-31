#!/usr/bin/env bash
# Decide whether a "/run-ci <commit>" comment approves CI for a fork PR, and if
# so point ci/pr-<number> at exactly that commit. Called by fork-pr-ci.yml.
#
# Input, all through the environment:
#   REPO       owner/name
#   PR         pull request number
#   COMMENTER  login of whoever wrote the comment
#   BODY       the comment text
# Uses gh (GH_TOKEN). Exit 0 with no output when the comment is not a command;
# exit 1 after commenting on the PR when it is refused. Anybody can comment, so
# somebody without write access gets no reply on the PR, only an error in the log.
set -euo pipefail

refuse() {
  echo "::error::$1"
  gh api -X POST "repos/$REPO/issues/$PR/comments" -f body="CI was not started for this PR: $1" >/dev/null
  exit 1
}

[[ "$PR" =~ ^[0-9]+$ ]] || { echo "bad PR number"; exit 1; }

# The command is the whole comment: /run-ci and the full 40-character commit id.
cmd=$(printf '%s' "$BODY" | tr -d '\r' | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')
if [[ "$cmd" != /run-ci* ]]; then
  exit 0
fi

perm=$(gh api "repos/$REPO/collaborators/$COMMENTER/permission" --jq .permission 2>/dev/null || echo none)
case "$perm" in
  admin|maintain|write) ;;
  *) echo "::error::the command came from someone without write access"; exit 1 ;;
esac

if [[ ! "$cmd" =~ ^/run-ci[[:space:]]+([0-9a-f]{40})$ ]]; then
  refuse "write the command as \`/run-ci\` followed by the full 40-character id of the commit you read, and nothing else."
fi
SHA="${BASH_REMATCH[1]}"

pr=$(gh api "repos/$REPO/pulls/$PR")
head_repo=$(printf '%s' "$pr" | jq -r '.head.repo.full_name // ""')
head=$(printf '%s' "$pr" | jq -r '.head.sha')
base=$(printf '%s' "$pr" | jq -r '.base.ref')
state=$(printf '%s' "$pr" | jq -r '.state')
[ "$head_repo" != "$REPO" ] || refuse "this PR is from a branch in this repository, so CI already runs on it."
[ "$state" = "open" ] || refuse "this PR is not open."
if [ "$head" != "$SHA" ]; then
  refuse "the commit named, ${SHA:0:9}, is not the PR's head (${head:0:9}). Read the latest commits and send \`/run-ci\` with the head's full id."
fi

# Files that decide what CI runs and with which secrets, old names included for
# files the PR renames. The list comes from comparing the base branch with the
# commit named, so it is about that commit and nothing pushed since. GitHub gives
# at most 300 files there, and a full list may have left one out, so a full or
# missing list is refused. Then check again that the head is the commit named.
compare=$(gh api "repos/$REPO/compare/$base...$SHA") || refuse "GitHub could not compare the commit named with $base."
listed=$(printf '%s' "$compare" | jq -r 'if (.files | type) == "array" then (.files | length) else -1 end')
if [ "$listed" -lt 0 ] || [ "$listed" -ge 300 ]; then
  refuse "GitHub did not list every file the commit named changes, so they cannot all be checked. A maintainer must review it and push it to a branch in this repository themselves."
fi
files=$(printf '%s' "$compare" | jq -r '.files[] | [.filename, (.previous_filename // "")] | @tsv')
head=$(gh api "repos/$REPO/pulls/$PR" --jq .head.sha)
[ "$head" = "$SHA" ] || refuse "new commits arrived while it was being checked. Read them and send \`/run-ci\` with the new head's full id."
blocked=$(printf '%s\n' "$files" | tr '\t' '\n' \
  | grep -E '^(\.circleci/|\.github/|\.claude/|scripts/|status-nuxt/)|^[^/]+\.sh$|^freegle$|^discourse-frontline/check\.sh$|(^|/)docker-compose[^/]*\.ya?ml$|(^|/)Dockerfile(\.[^/]*)?$|(^|/)(package(-lock)?\.json|npm-shrinkwrap\.json|\.npmrc|composer\.(json|lock)|go\.(mod|sum))$' || true)
if [ -n "$blocked" ]; then
  list=$(printf '%s' "$blocked" | head -20 | sed 's/^/- /')
  refuse "it changes files that control what CI runs and with which secrets, so it cannot be started from a comment. A maintainer must review it and push it to a branch in this repository themselves.
$list"
fi

branch="ci/pr-$PR"
if gh api "repos/$REPO/git/ref/heads/$branch" >/dev/null 2>&1; then
  gh api -X PATCH "repos/$REPO/git/refs/heads/$branch" -f sha="$SHA" -F force=true >/dev/null
else
  gh api -X POST "repos/$REPO/git/refs" -f ref="refs/heads/$branch" -f sha="$SHA" >/dev/null
fi
echo "Mirrored $SHA to $branch"
if [ -n "${GITHUB_ENV:-}" ]; then
  { echo "BRANCH=$branch"; echo "SHA=$SHA"; } >> "$GITHUB_ENV"
fi
gh api -X POST "repos/$REPO/issues/$PR/comments" \
  -f body="CI started for commit ${SHA:0:9} (approved by @$COMMENTER), on branch \`$branch\`. Its result is reported on this PR. A later push needs a fresh review and a new \`/run-ci\` with that commit's id." >/dev/null
