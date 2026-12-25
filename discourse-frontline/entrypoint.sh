#!/bin/sh
set -e

echo "=== Discourse helper starting as $(id -un) ==="

# The model login has two modes, both through the same SDK call:
#   subscription - CLAUDE_CODE_OAUTH_TOKEN, from `claude setup-token`. On live this is the
#                  claude-broker gateway's password, with ANTHROPIC_BASE_URL pointing at it.
#   api          - only ANTHROPIC_API_KEY, metered billing.
# The token wins: the SDK bills the API whenever a key is set, so the key is dropped when a
# token is present.
if [ -n "$CLAUDE_CODE_OAUTH_TOKEN" ]; then
  unset ANTHROPIC_API_KEY
  echo "Claude auth: token (subscription or broker)"
elif [ -n "$ANTHROPIC_API_KEY" ]; then
  echo "Claude auth: API key"
else
  echo "WARNING: no CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY: the helper cannot draft"
fi

echo "Mode: ${FRONTLINE_MODE:-suggest}"

exec node --disable-warning=ExperimentalWarning bin/frontline.mjs run
