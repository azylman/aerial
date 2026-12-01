#!/usr/bin/env bash
set -euo pipefail

HAS_BUILDS="${HAS_BUILDS:-true}"
MATRIX_JSON="${MATRIX_JSON:-[]}"
GITHUB_OUTPUT="${GITHUB_OUTPUT:-}"

write_outputs() {
  local matrix="$1"
  local has_builds="$2"
  if [ -n "$GITHUB_OUTPUT" ]; then
    {
      echo "matrix=${matrix}"
      echo "has_builds=${has_builds}"
    } >> "$GITHUB_OUTPUT"
  fi
}

COUNT=$(printf '%s' "$MATRIX_JSON" | jq 'length')
if [ "$HAS_BUILDS" != "true" ] || [ "$COUNT" -eq 0 ]; then
  write_outputs "[]" "false"
  echo "Filtered deploy images: 0/0 changed (has_builds=false)"
  exit 0
fi

: "${OWNER:?OWNER is required}"
: "${TREE_SHA:?TREE_SHA is required}"

declare -a ENTRY_JSON=()
declare -a ENTRY_SVC=()
declare -a ENTRY_RDIG=()
declare -a ENTRY_STATE=()
declare -a PENDING_IDX=()
declare -a BAZEL_TARGETS=()

for (( i = 0; i < COUNT; i++ )); do
  entry=$(printf '%s' "$MATRIX_JSON" | jq -c ".[$i]")
  svc=$(printf '%s' "$entry" | jq -r '.service')
  img=$(printf '%s' "$entry" | jq -r '.image_name')
  typ=$(printf '%s' "$entry" | jq -r '.type // "bazel"')

  ENTRY_JSON[$i]="$entry"
  ENTRY_SVC[$i]="$svc"

  tdig=$(crane digest "ghcr.io/${OWNER}/${img}:tree-${TREE_SHA}" 2>/dev/null || true)
  rdig=$(crane digest "ghcr.io/${OWNER}/${img}:latest" 2>/dev/null || true)
  ENTRY_RDIG[$i]="$rdig"

  if [ -n "$tdig" ]; then
    if [ -n "$rdig" ] && [ "$tdig" = "$rdig" ]; then
      echo "Skipping ${svc}: tree-${TREE_SHA} digest matches :latest (${tdig})" >&2
      ENTRY_STATE[$i]="skip"
    else
      ENTRY_STATE[$i]="keep"
    fi
  elif [ "$typ" = "bazel" ]; then
    BAZEL_TARGETS+=("//images:${svc}")
    PENDING_IDX+=("$i")
    ENTRY_STATE[$i]="pending"
  else
    ENTRY_STATE[$i]="keep"
  fi
done

if [ "${#BAZEL_TARGETS[@]}" -gt 0 ]; then
  bazel build --remote_download_toplevel "${BAZEL_TARGETS[@]}"
  for i in "${PENDING_IDX[@]}"; do
    svc="${ENTRY_SVC[$i]}"
    rdig="${ENTRY_RDIG[$i]}"
    ldig=$(jq -r '.manifests[0].digest // empty' "bazel-bin/images/${svc}/index.json" 2>/dev/null || true)
    if [ -n "$ldig" ] && [ -n "$rdig" ] && [ "$ldig" = "$rdig" ]; then
      echo "Skipping ${svc}: local Bazel digest matches :latest (${ldig})" >&2
      ENTRY_STATE[$i]="skip"
    else
      ENTRY_STATE[$i]="keep"
    fi
  done
fi

KEPT_COUNT=0
KEPT_LINES=""
for (( i = 0; i < COUNT; i++ )); do
  if [ "${ENTRY_STATE[$i]}" = "keep" ]; then
    KEPT_LINES+="${ENTRY_JSON[$i]}"$'\n'
    KEPT_COUNT=$((KEPT_COUNT + 1))
  fi
done

if [ "$KEPT_COUNT" -gt 0 ]; then
  FILTERED_JSON=$(printf '%s' "$KEPT_LINES" | jq -sc '.')
  OUT_HAS_BUILDS="true"
else
  FILTERED_JSON="[]"
  OUT_HAS_BUILDS="false"
fi

write_outputs "$FILTERED_JSON" "$OUT_HAS_BUILDS"
echo "Filtered deploy images: ${KEPT_COUNT}/${COUNT} changed (has_builds=${OUT_HAS_BUILDS})"
