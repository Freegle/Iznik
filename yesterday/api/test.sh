#!/bin/bash
# Runs server.test.js against the backup service in a throwaway container. Needs docker.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
docker run --rm --tmpfs /data -v "$PWD:/src:ro" -w /app node:22-alpine \
    sh -c 'cp /src/package*.json /src/server.js /src/server.test.js . && npm install --omit=dev --no-audit --no-fund --silent && node --test server.test.js'
