# syntax=docker/dockerfile:1
# Pure OS + toolchain base image for aerial-infisical-mcp (no standby.js or entrypoint.sh).

FROM node:26-alpine

# Install tini init and curl for OPTIONS healthcheck
RUN apk add --no-cache tini curl

# Install @infisical/mcp, symlink binary, and purge npm/corepack bloat
RUN --mount=type=cache,target=/root/.npm \
    npm install -g @infisical/mcp@0.1.0 && \
    ln -s /usr/local/bin/mcp /usr/local/bin/infisical-mcp && \
    rm -rf /usr/local/lib/node_modules/npm /usr/local/bin/npm /usr/local/bin/npx /usr/local/bin/corepack

# Stateless streamable-http proxy sharing one long-lived stdio child across all callers
COPY --link --from=ghcr.io/tbxark/mcp-proxy:v1.1.0 /main /usr/local/bin/mcp-proxy

WORKDIR /app

ENV PORT=4007
EXPOSE 4007

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["/usr/local/bin/entrypoint.sh"]
