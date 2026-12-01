#!/usr/bin/env bash
set -euo pipefail
: "${OWNER:?}" "${MATRIX_JSON:?}" "${SHA:?}"

# Promote non-eri dependencies before eri-restate and eri to prevent RPC skew on restart
pids=""
for IMG in $(echo "$MATRIX_JSON" | jq -r '.[] | select(.service != "eri" and .service != "eri-restate") | .image_name'); do
  echo "Promoting non-eri manifest ghcr.io/${OWNER}/${IMG}:${SHA} -> ghcr.io/${OWNER}/${IMG}:latest"
  crane tag "ghcr.io/${OWNER}/${IMG}:${SHA}" "latest" &
  pids="$pids $!"
done
for pid in $pids; do
  wait "$pid" || exit 1
done

if echo "$MATRIX_JSON" | jq -e '.[] | select(.service == "eri-restate")' >/dev/null; then
  echo "Promoting eri-restate manifest ghcr.io/${OWNER}/aerial-eri-restate:${SHA} -> ghcr.io/${OWNER}/aerial-eri-restate:latest"
  crane tag "ghcr.io/${OWNER}/aerial-eri-restate:${SHA}" "latest"
fi

if echo "$MATRIX_JSON" | jq -e '.[] | select(.service == "eri")' >/dev/null; then
  echo "Promoting eri manifest ghcr.io/${OWNER}/aerial-eri:${SHA} -> ghcr.io/${OWNER}/aerial-eri:latest"
  crane tag "ghcr.io/${OWNER}/aerial-eri:${SHA}" "latest"
fi
