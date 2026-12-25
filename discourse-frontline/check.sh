#!/bin/sh
# Run the unit suite. No containers, no network, no model: the forum, the model and the
# Freegle API are stand-ins, and the Agent SDK is never loaded. Needs Node 22.13 or later
# and nothing installed.
cd "$(dirname "$0")" || exit 1
node -e 'const [a, b] = process.versions.node.split(".").map(Number); process.exit(a > 22 || (a === 22 && b >= 13) ? 0 : 1)' || {
  echo "check.sh needs Node 22.13 or later (this is $(node -v))" >&2
  exit 1
}
exec node --disable-warning=ExperimentalWarning --test --test-reporter=spec "test/*.test.mjs"
