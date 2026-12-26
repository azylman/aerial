# syntax=docker/dockerfile:1
# Pure OS + toolchain base image for aerial-kernel-mcp (Playwright MCP via patchright-core over CDP).

FROM node:26-alpine

# Install tini init
RUN apk add --no-cache tini

# Chromium runs in the kernel-browser pod; never download browsers here
ENV PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1

# Install patchright-core and purge npm/corepack bloat
RUN --mount=type=cache,target=/root/.npm \
    npm install -g patchright-core@1.66.1 && \
    rm -rf /usr/local/lib/node_modules/npm /usr/local/bin/npm /usr/local/bin/npx /usr/local/bin/corepack

WORKDIR /app

ENV PORT=8080
EXPOSE 8080

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["node", "/usr/local/bin/entrypoint.js"]
