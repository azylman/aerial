#!/bin/sh
set -e

mkdir -p /config /app/config

CORE_HOMEPAGE_DIR="/app/core-homepage"
for d in /local/core-homepage /share/aerial/services/homepage; do
    if [ -d "$d" ]; then CORE_HOMEPAGE_DIR="$d"; break; fi
done

NODE_PATH=/app/node_modules node "$CORE_HOMEPAGE_DIR/prepare-config.js"
[ "$(id -u)" = "0" ] && chown -R node:node /config /app/config 2>/dev/null || true

if [ -f /config/runtime.env ]; then
    set -a; . /config/runtime.env; set +a
fi

export HOMEPAGE_ALLOWED_HOSTS="${HOMEPAGE_ALLOWED_HOSTS:-*}"
if [ $# -eq 0 ]; then set -- node server.js; fi
exec /usr/local/bin/docker-entrypoint.sh "$@"
