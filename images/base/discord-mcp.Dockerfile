# syntax=docker/dockerfile:1
# Pure upstream Node base image for aerial-discord-mcp (zero local repo files).
# -----------------------------------------------------------------------------
# Stage 1: Build upstream vianaz/mcp-discord TypeScript project
# -----------------------------------------------------------------------------
FROM node:26-alpine AS node-build
WORKDIR /app

# Download pinned release tarball directly, isolate McpServer protocol instance per HTTP session,
# and register Discord client error/shardError listeners so transient WebSocket handshake timeouts
# do not crash the process as unhandled EventEmitter error events.
RUN wget -qO- https://github.com/vianaz/mcp-discord/archive/f350aac986338cf14d9b210104cb594385347508.tar.gz | tar -xz --strip-components=1 && \
    sed -i 's/await server\.connect(transport);/await createMcpServer(discord).connect(transport);/g' src/app.ts && \
    grep -q 'await createMcpServer(discord).connect(transport);' src/app.ts && \
    node -e 'const fs=require("fs"),f="src/app.ts",a="    if (token) {";let s=fs.readFileSync(f,"utf8");if(s.split(a).length!==2)throw new Error("expected exactly one anchor match in "+f);const h="    client.on(\x27error\x27, (err: Error) => {\n        process.stderr.write(\x27Discord client error: \x27 + String(err) + \x27\\n\x27);\n    });\n    client.on(\x27shardError\x27, (err: Error, shardId: number) => {\n        process.stderr.write(\x27Discord shard \x27 + String(shardId) + \x27 error: \x27 + String(err) + \x27\\n\x27);\n    });\n";fs.writeFileSync(f,s.replace(a,h+a));' && \
    grep -q "client.on('shardError'" src/app.ts

# Install dependencies with cache mount and build TypeScript
RUN --mount=type=cache,target=/root/.npm npm install --ignore-scripts
RUN npm run build
RUN npm prune --omit=dev --ignore-scripts

# Patch @discordjs/ws WebSocketShard#destroy() (upstream discordjs/discord.js#11716 / #11737):
# close sockets still in CONNECTING state with a no-op error listener so an orphaned opening
# handshake timeout cannot crash Node with an unhandled 'error' event. Fails loudly on build
# if a future @discordjs/ws update changes the anchor line.
RUN node -e 'const fs=require("fs"),a="      this.connection.onerror = null;\n";for(const [f,wsRef] of [["index.js","import_ws.WebSocket"],["defaultWorker.js","import_ws.WebSocket"],["index.mjs","WebSocket"],["defaultWorker.mjs","WebSocket"]]){const p="node_modules/@discordjs/ws/dist/"+f;const s=fs.readFileSync(p,"utf8");if(s.split(a).length!==2)throw new Error("expected exactly one anchor match in "+p);const r="      if (this.connection.readyState === "+wsRef+".CONNECTING) {\n        this.connection.onerror = () => {};\n        this.connection.close();\n      } else {\n  "+a+"      }\n";fs.writeFileSync(p,s.replace(a,r));}' && \
    grep -q "import_ws.WebSocket.CONNECTING" node_modules/@discordjs/ws/dist/index.js && \
    grep -q "WebSocket.CONNECTING" node_modules/@discordjs/ws/dist/index.mjs && \
    grep -q "import_ws.WebSocket.CONNECTING" node_modules/@discordjs/ws/dist/defaultWorker.js && \
    grep -q "WebSocket.CONNECTING" node_modules/@discordjs/ws/dist/defaultWorker.mjs

# -----------------------------------------------------------------------------
# Stage 2: Production Runtime
# -----------------------------------------------------------------------------
FROM node:26-alpine
WORKDIR /app

# Purge npm, corepack, and yarn runtime bloat (not needed; node runs build/app.js)
RUN rm -rf /usr/local/lib/node_modules/npm /usr/local/bin/npm /usr/local/bin/npx /usr/local/bin/corepack /opt/yarn* /root/.npm

# Copy compiled Node upstream files with decoupled layers
COPY --from=node-build --link /app/build ./build
COPY --from=node-build --link /app/package.json ./
COPY --from=node-build --link /app/node_modules ./node_modules

ENV PORT=8080

EXPOSE 8080

CMD ["node", "build/app.js", "--transport", "http", "--port", "8080"]
