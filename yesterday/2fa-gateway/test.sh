#!/bin/bash
# Builds the gateway image and runs gateway.test.js inside it. Needs docker.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
IMAGE="yesterday-2fa-test"
docker build -q -t "$IMAGE" . >/dev/null
HOSTS=(); n=10
for name in yesterday-index yesterday-api freegle-freegle-dev freegle-modtools-dev freegle-phpmyadmin freegle-mailhog freegle-apiv2; do
    HOSTS+=(--add-host "$name:127.0.0.$n"); n=$((n + 1))
done
docker run --rm "${HOSTS[@]}" -v "$PWD/gateway.test.js:/app/gateway.test.js:ro" "$IMAGE" node --test gateway.test.js
