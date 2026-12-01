#!/usr/bin/env bash
set -euo pipefail
: "${MATRIX_JSON:?}" "${OWNER:?}" "${SHA:?}" "${TREE_SHA:?}" "${EVENT_NAME:?}" "${REF:?}" "${GITHUB_REPOSITORY:?}"
HAS_BUILDS="${HAS_BUILDS:-true}"; FORCE_ALL="${FORCE_ALL:-false}"; PUSH_ALLOWED="${PUSH_ALLOWED:-false}"; METADATA_ALLOWED="${METADATA_ALLOWED:-false}"
PUSH_CONCURRENCY="${PUSH_CONCURRENCY:-4}"; [[ "$PUSH_CONCURRENCY" =~ ^[1-9][0-9]*$ ]] || PUSH_CONCURRENCY=4
TMP_DIR=$(mktemp -d); COUNT=$(printf '%s' "$MATRIX_JSON" | jq 'length')
declare -a ENTRY_JSON=() ENTRY_SVC=() ENTRY_IMG=() ENTRY_TYPE=() ENTRY_HIT=() ENTRY_CID=() ENTRY_BAZEL_OK=() BAZEL_TARGETS=() WORKER_PIDS=()
FINALIZE_STATE="failure"
cleanup() {
  if [ "${#WORKER_PIDS[@]}" -gt 0 ]; then local p; for p in "${WORKER_PIDS[@]}"; do pkill -TERM -P "$p" 2>/dev/null || true; kill -TERM "$p" 2>/dev/null || true; done; wait "${WORKER_PIDS[@]}" 2>/dev/null || true; fi
  if [ "$METADATA_ALLOWED" = "true" ]; then
    for ((j = 0; j < ${#ENTRY_CID[@]}; j++)); do
      if [ -n "${ENTRY_CID[j]:-}" ] && [ ! -f "${TMP_DIR}/done-${j}" ]; then
        SERVICE_JSON="${ENTRY_JSON[j]}" MATRIX_JSON="$MATRIX_JSON" HAS_BUILDS="$HAS_BUILDS" RESULT_CHECK_ID="${ENTRY_CID[j]}" STEPS_JSON='{}' JOB_STATUS="$FINALIZE_STATE" PUSH_ALLOWED="$PUSH_ALLOWED" TREE_SHA="$TREE_SHA" IMAGE_DIGEST="" node scripts/build-metadata.cjs result || true
        : > "${TMP_DIR}/done-${j}"
      fi
    done
  fi
  rm -rf "$TMP_DIR"
}
trap 'FINALIZE_STATE="cancelled"; exit 130' INT; trap 'FINALIZE_STATE="cancelled"; exit 143' TERM; trap cleanup EXIT
[ "$COUNT" -eq 0 ] && exit 0
ALLOW_TREE_CACHE=false
if { [ "$EVENT_NAME" = "push" ] || [ "$EVENT_NAME" = "workflow_dispatch" ]; } && [ "$REF" = "refs/heads/main" ] && [ "$FORCE_ALL" != "true" ]; then ALLOW_TREE_CACHE=true; fi
for ((i = 0; i < COUNT; i++)); do
  e=$(printf '%s' "$MATRIX_JSON" | jq -c ".[$i]")
  svc=$(printf '%s' "$e" | jq -r '.service'); img=$(printf '%s' "$e" | jq -r '.image_name'); typ=$(printf '%s' "$e" | jq -r '.type // "bazel"'); hit=false
  if [ "$ALLOW_TREE_CACHE" = "true" ] && crane digest "ghcr.io/${OWNER}/${img}:tree-${TREE_SHA}" >/dev/null 2>&1; then hit=true; fi
  ENTRY_JSON[i]="$e"; ENTRY_SVC[i]="$svc"; ENTRY_IMG[i]="$img"; ENTRY_TYPE[i]="$typ"; ENTRY_HIT[i]="$hit"; ENTRY_CID[i]=""; ENTRY_BAZEL_OK[i]=1
  if [ "$typ" = "bazel" ] && [ "$hit" != "true" ]; then BAZEL_TARGETS+=("//images:${svc}"); [ "$PUSH_ALLOWED" = "true" ] && BAZEL_TARGETS+=("//images:push_${svc}"); fi
done
OVERALL_FAIL=0
if [ "$METADATA_ALLOWED" = "true" ]; then
  for ((i = 0; i < COUNT; i++)); do
    out="${TMP_DIR}/run-${i}.out"; : > "$out"
    if SERVICE_JSON="${ENTRY_JSON[i]}" MATRIX_JSON="$MATRIX_JSON" HAS_BUILDS="$HAS_BUILDS" GITHUB_OUTPUT="$out" node scripts/build-metadata.cjs running; then ENTRY_CID[i]=$(sed -n 's/^check_id=//p' "$out" | tail -n 1); else OVERALL_FAIL=1; fi
  done
fi
if [ "${#BAZEL_TARGETS[@]}" -gt 0 ] && ! bazel build --keep_going --remote_download_toplevel "${BAZEL_TARGETS[@]}"; then
  OVERALL_FAIL=1
  for ((i = 0; i < COUNT; i++)); do
    if [ "${ENTRY_TYPE[i]}" = "bazel" ] && [ "${ENTRY_HIT[i]}" != "true" ]; then svc_targets=("//images:${ENTRY_SVC[i]}"); [ "$PUSH_ALLOWED" = "true" ] && svc_targets+=("//images:push_${ENTRY_SVC[i]}"); bazel build --remote_download_toplevel "${svc_targets[@]}" || ENTRY_BAZEL_OK[i]=0; fi
  done
fi

process_entry() {
  local i="$1" svc="${ENTRY_SVC[$1]}" img="${ENTRY_IMG[$1]}" typ="${ENTRY_TYPE[$1]}" hit="${ENTRY_HIT[$1]}" status="success" steps='{}' digest=""
  if [ "$hit" = "true" ]; then
    local src="ghcr.io/${OWNER}/${img}:tree-${TREE_SHA}"; echo "Reusing existing tree-cache image ${src} for ${SHA}"
    if crane tag "$src" "${SHA}"; then digest=$(crane digest "$src" 2>/dev/null || true); steps='{"cache_push":{"outcome":"success"}}'
    else status="failure"; : > "${TMP_DIR}/fail-${i}"; steps='{"cache_push":{"outcome":"failure"}}'; fi
  elif [ "$typ" = "bazel" ]; then
    if [ "${ENTRY_BAZEL_OK[i]}" -ne 1 ]; then status="failure"; : > "${TMP_DIR}/fail-${i}"; steps='{"cache_push":{"outcome":"failure"}}'
    elif [ "$PUSH_ALLOWED" = "true" ]; then
      local idx="bazel-bin/images/${svc}/index.json" push_bin="bazel-bin/images/push_push_${svc}.sh" targs=(--tag "tree-${TREE_SHA}") ldig="" rdig=""
      [ -f "$idx" ] && ldig=$(jq -r '.manifests[0].digest // empty' "$idx" 2>/dev/null || true)
      digest="$ldig"
      [ "$EVENT_NAME" != "pull_request" ] && targs+=(--tag "${SHA}")
      if [ "$FORCE_ALL" != "true" ] && [ -n "$ldig" ]; then
        rdig=$(crane digest "ghcr.io/${OWNER}/${img}:latest" 2>/dev/null || true)
      fi
      if [ -n "$rdig" ] && [ "$ldig" = "$rdig" ]; then
        local ref="ghcr.io/${OWNER}/${img}@${ldig}"
        echo "Image ${svc} matches :latest digest ${ldig}; tagging ${ref} without push"
        if crane tag "$ref" "tree-${TREE_SHA}" && { [ "$EVENT_NAME" = "pull_request" ] || crane tag "$ref" "${SHA}"; }; then
          steps='{"cache_push":{"outcome":"success"}}'
        else
          status="failure"; : > "${TMP_DIR}/fail-${i}"; steps='{"cache_push":{"outcome":"failure"}}'
        fi
      else
        [ -x "$push_bin" ] || push_bin="bazel-bin/images/push_${svc}.sh"
        if [ ! -x "$push_bin" ]; then echo "::error::Missing executable oci_push script for ${svc}" >&2; status="failure"; : > "${TMP_DIR}/fail-${i}"; steps='{"cache_push":{"outcome":"failure"}}'
        elif "$push_bin" --repository "ghcr.io/${OWNER}/${img}" "${targs[@]}"; then
          local pd; pd=$(crane digest "ghcr.io/${OWNER}/${img}:tree-${TREE_SHA}" 2>/dev/null || true); [ -n "$pd" ] && digest="$pd"
          if [ -z "$digest" ]; then echo "::error::Failed to extract image digest for ${svc}" >&2; status="failure"; : > "${TMP_DIR}/fail-${i}"; steps='{"cache_push":{"outcome":"failure"}}'
          else steps='{"cache_push":{"outcome":"success"}}'; fi
        else status="failure"; : > "${TMP_DIR}/fail-${i}"; steps='{"cache_push":{"outcome":"failure"}}'; fi
      fi
    else steps='{"cache_push":{"outcome":"success"}}'; fi
  else echo "::error::Unknown image build type '${typ}' for '${svc}'" >&2; status="failure"; : > "${TMP_DIR}/fail-${i}"; fi
  if [ "$METADATA_ALLOWED" = "true" ] && [ -n "${ENTRY_CID[i]}" ]; then
    if SERVICE_JSON="${ENTRY_JSON[i]}" MATRIX_JSON="$MATRIX_JSON" HAS_BUILDS="$HAS_BUILDS" RESULT_CHECK_ID="${ENTRY_CID[i]}" STEPS_JSON="$steps" JOB_STATUS="$status" PUSH_ALLOWED="$PUSH_ALLOWED" TREE_SHA="$TREE_SHA" IMAGE_DIGEST="$digest" node scripts/build-metadata.cjs result; then : > "${TMP_DIR}/done-${i}"; else : > "${TMP_DIR}/fail-${i}"; fi
  fi
}
RUNNING=0
for ((i = 0; i < COUNT; i++)); do
  while [ "$RUNNING" -ge "$PUSH_CONCURRENCY" ]; do wait -n || OVERALL_FAIL=1; RUNNING=$((RUNNING - 1)); done; process_entry "$i" & WORKER_PIDS+=("$!"); RUNNING=$((RUNNING + 1))
done
while [ "$RUNNING" -gt 0 ]; do wait -n || OVERALL_FAIL=1; RUNNING=$((RUNNING - 1)); done
for ((i = 0; i < COUNT; i++)); do [ -f "${TMP_DIR}/fail-${i}" ] && OVERALL_FAIL=1; done
[ "$OVERALL_FAIL" -eq 0 ]
