# The Discourse helper: Node, the Agent SDK, and this service's own code. Nothing else.
# No repository checkout and no .env are copied in. The code tree the model may read is
# exported at run time into the state volume (`bin/frontline.mjs sync code`), from the public
# repository, so it is always current and never part of the image.
FROM node:22-slim

# git fetches the public repository for the code tree; ripgrep is the SDK's Grep tool.
RUN apt-get update && apt-get install -y --no-install-recommends \
    git \
    ripgrep \
    ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

# Only what the service needs, installed from the lock file with no dev dependencies.
COPY --chown=node:node package.json package-lock.json ./
RUN npm ci --omit=dev && npm cache clean --force

COPY --chown=node:node bin ./bin
COPY --chown=node:node src ./src
COPY --chown=node:node eval ./eval
COPY --chown=node:node entrypoint.sh ./entrypoint.sh
RUN chmod +x /app/entrypoint.sh

# The state directory is the volume's mount point. It is created and owned here so a fresh
# volume inherits the owner and the non-root user can write to it.
RUN mkdir -p /app/state && chown node:node /app/state

ENV HOME=/home/node \
    FRONTLINE_STATE_DIR=/app/state \
    NODE_ENV=production

USER node

ENTRYPOINT ["/app/entrypoint.sh"]
