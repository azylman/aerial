#!/usr/bin/env bash
set -euo pipefail
: "${MATRIX_JSON:?}" "${OWNER:?}" "${SHA:?}" "${TREE_SHA:?}" "${EVENT_NAME:?}" "${REF:?}" "${GITHUB_REPOSITORY:?}"
HAS_BUILDS="${HAS_BUILDS:-true}"; FORCE_ALL="${FORCE_ALL:-false}"
PUSH_ALLOWED="${PUSH_ALLOWED:-false}"; METADATA_ALLOWED="${METADATA_ALLOWED:-false}"

TMP_DIR=$(mktemp -d); COUNT=$(printf '%s' "$MATRIX_JSON" | jq 'length')
declare -a ENTRY_JSON=() ENTRY_SVC=() ENTRY_IMG=() ENTRY_TYPE=() ENTRY_CTX=() ENTRY_FILE=() ENTRY_BC=() ENTRY_HIT=() ENTRY_CID=() ENTRY_DONE=() BAZEL_TARGETS=()
FINALIZE_STATE="failure"
cleanup() {
  if [ "$METADATA_ALLOWED" = "true" ]; then
    for ((j = 0; j < ${#ENTRY_CID[@]}; j++)); do
      if [ -n "${ENTRY_CID[j]:-}" ] && [ "${ENTRY_DONE[j]:-0}" -eq 0 ]; then
        SERVICE_JSON="${ENTRY_JSON[j]}" MATRIX_JSON="$MATRIX_JSON" HAS_BUILDS="$HAS_BUILDS" RESULT_CHECK_ID="${ENTRY_CID[j]}" \
          STEPS_JSON='{}' JOB_STATUS="$FINALIZE_STATE" PUSH_ALLOWED="$PUSH_ALLOWED" TREE_SHA="$TREE_SHA" IMAGE_DIGEST="" \
          node scripts/build-metadata.cjs result || true
        ENTRY_DONE[j]=1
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
  ENTRY_JSON[i]="$e"; ENTRY_SVC[i]="$svc"; ENTRY_IMG[i]="$img"; ENTRY_TYPE[i]="$typ"
  ENTRY_CTX[i]=$(printf '%s' "$e" | jq -r '.context // ""'); ENTRY_FILE[i]=$(printf '%s' "$e" | jq -r '.file // ""')
  ENTRY_BC[i]=$(printf '%s' "$e" | jq -r '.build_contexts // ""'); ENTRY_HIT[i]="$hit"; ENTRY_CID[i]=""; ENTRY_DONE[i]=0
  [ "$typ" = "bazel" ] && [ "$hit" != "true" ] && BAZEL_TARGETS+=("//images:${svc}")
done

OVERALL_FAIL=0; BAZEL_FAILED=0
if [ "$METADATA_ALLOWED" = "true" ]; then
  for ((i = 0; i < COUNT; i++)); do
    out="${TMP_DIR}/run-${i}.out"; : > "$out"
    if SERVICE_JSON="${ENTRY_JSON[i]}" MATRIX_JSON="$MATRIX_JSON" HAS_BUILDS="$HAS_BUILDS" GITHUB_OUTPUT="$out" node scripts/build-metadata.cjs running; then
      ENTRY_CID[i]=$(sed -n 's/^check_id=//p' "$out" | tail -n 1)
    else OVERALL_FAIL=1; fi
  done
fi

if [ "${#BAZEL_TARGETS[@]}" -gt 0 ] && ! bazel build --keep_going --remote_download_toplevel "${BAZEL_TARGETS[@]}"; then BAZEL_FAILED=1; OVERALL_FAIL=1; fi

for ((i = 0; i < COUNT; i++)); do
  svc="${ENTRY_SVC[i]}"; img="${ENTRY_IMG[i]}"; typ="${ENTRY_TYPE[i]}"; hit="${ENTRY_HIT[i]}"; status="success"; steps='{}'; digest=""
  if [ "$hit" = "true" ]; then
    src="ghcr.io/${OWNER}/${img}:tree-${TREE_SHA}"; echo "Reusing existing tree-cache image ${src} for ${SHA}"
    if crane tag "$src" "${SHA}"; then digest=$(crane digest "$src" 2>/dev/null || true); steps='{"cache_push":{"outcome":"success"}}'
    else status="failure"; OVERALL_FAIL=1; steps='{"cache_push":{"outcome":"failure"}}'; fi
  elif [ "$typ" = "bazel" ]; then
    if [ "$BAZEL_FAILED" -ne 0 ] && ! bazel build --remote_download_toplevel "//images:${svc}"; then status="failure"; OVERALL_FAIL=1; steps='{"cache_push":{"outcome":"failure"}}'
    elif [ "$PUSH_ALLOWED" = "true" ]; then
      idx="bazel-bin/images/${svc}/index.json"; [ -f "$idx" ] && digest=$(jq -r '.manifests[0].digest // empty' "$idx" 2>/dev/null || true)
      targs=(--tag "tree-${TREE_SHA}"); [ "$EVENT_NAME" != "pull_request" ] && targs+=(--tag "${SHA}")
      if bazel run "//images:push_${svc}" -- --repository "ghcr.io/${OWNER}/${img}" "${targs[@]}"; then
        pd=$(crane digest "ghcr.io/${OWNER}/${img}:tree-${TREE_SHA}" 2>/dev/null || true); [ -n "$pd" ] && digest="$pd"
        if [ -z "$digest" ]; then echo "::error::Failed to extract image digest for ${svc}" >&2; status="failure"; OVERALL_FAIL=1; steps='{"cache_push":{"outcome":"failure"}}'
        else steps='{"cache_push":{"outcome":"success"}}'; fi
      else status="failure"; OVERALL_FAIL=1; steps='{"cache_push":{"outcome":"failure"}}'; fi
    else steps='{"cache_push":{"outcome":"success"}}'; fi
  elif [ "$typ" = "docker" ]; then
    stage_ok=1
    if [ "$svc" = "eri-restate" ]; then
      if ! (bazel build --remote_download_toplevel //services/eri-restate/cmd/eri-restate:eri-restate //services/eri/cmd/hook-guard:hook-guard //services/eri/cmd/transcript-search:transcript-search \
        && mkdir -p .bazel-stage && cp -L bazel-bin/services/eri-restate/cmd/eri-restate/eri-restate_/eri-restate .bazel-stage/eri-restate \
        && cp -L bazel-bin/services/eri/cmd/hook-guard/hook-guard_/hook-guard .bazel-stage/hook-guard \
        && cp -L bazel-bin/services/eri/cmd/transcript-search/transcript-search_/transcript-search .bazel-stage/transcript-search); then stage_ok=0; fi
    fi
    if [ "$stage_ok" -ne 1 ]; then status="failure"; OVERALL_FAIL=1; steps='{"image_push":{"outcome":"failure"}}'
    else
      mf="${TMP_DIR}/meta-${i}.json"; bargs=(buildx build --file "${ENTRY_FILE[i]}" --metadata-file "$mf" --tag "ghcr.io/${OWNER}/${img}:tree-${TREE_SHA}")
      [ "$EVENT_NAME" != "pull_request" ] && bargs+=(--tag "ghcr.io/${OWNER}/${img}:${SHA}")
      bargs+=(--label "org.opencontainers.image.revision=${SHA}" --label "org.opencontainers.image.source=https://github.com/${GITHUB_REPOSITORY}" --label "aerial.commit_sha=${SHA}" --label "aerial.service=${svc}")
      if [ -n "${ENTRY_BC[i]}" ]; then while IFS= read -r bc; do bc="${bc#"${bc%%[![:space:]]*}"}"; bc="${bc%"${bc##*[![:space:]]}"}"; [ -n "$bc" ] && bargs+=(--build-context "$bc"); done <<< "${ENTRY_BC[i]}"; fi
      [ "$PUSH_ALLOWED" = "true" ] && bargs+=(--push); bargs+=("${ENTRY_CTX[i]}")
      if docker "${bargs[@]}"; then [ -f "$mf" ] && digest=$(jq -r '."containerimage.digest" // empty' "$mf" 2>/dev/null || true); steps='{"image_push":{"outcome":"success"}}'
      else status="failure"; OVERALL_FAIL=1; steps='{"image_push":{"outcome":"failure"}}'; fi
    fi
  else echo "::error::Unknown image build type '${typ}' for '${svc}'" >&2; status="failure"; OVERALL_FAIL=1; fi

  if [ "$METADATA_ALLOWED" = "true" ] && [ -n "${ENTRY_CID[i]}" ]; then
    ENTRY_DONE[i]=1
    SERVICE_JSON="${ENTRY_JSON[i]}" MATRIX_JSON="$MATRIX_JSON" HAS_BUILDS="$HAS_BUILDS" RESULT_CHECK_ID="${ENTRY_CID[i]}" \
      STEPS_JSON="$steps" JOB_STATUS="$status" PUSH_ALLOWED="$PUSH_ALLOWED" TREE_SHA="$TREE_SHA" IMAGE_DIGEST="$digest" \
      node scripts/build-metadata.cjs result || OVERALL_FAIL=1
  fi
done
[ "$OVERALL_FAIL" -eq 0 ]
