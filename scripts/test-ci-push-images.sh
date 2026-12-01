#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd); SCRIPT="$REPO_ROOT/scripts/ci-push-images.sh"
TMP_ROOT=$(mktemp -d); trap 'rm -rf "$TMP_ROOT"' EXIT
SHA="1111111111111111111111111111111111111111"; TREE_SHA="2222222222222222222222222222222222222222"

setup_case() {
  local d="$TMP_ROOT/$1"; mkdir -p "$d/bin" "$d/work"; : > "$d/calls.log"
  cat > "$d/bin/bazel" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
echo "bazel $*" >> "$MOCK_LOG"
if [ "${1:-}" = "build" ]; then
  for a in "$@"; do
    if [[ "$a" == //images:push_* ]] && { [ -z "${MOCK_BAZEL_FAIL_ON:-}" ] || [[ "$a" != *"$MOCK_BAZEL_FAIL_ON"* ]]; }; then
      s="${a#//images:push_}"; mkdir -p "bazel-bin/images"
      printf '#!/usr/bin/env bash\nset -euo pipefail\nif [ -n "${MOCK_PUSH_BARRIER_DIR:-}" ]; then\n  mkdir -p "$MOCK_PUSH_BARRIER_DIR/a-%s" && : > "$MOCK_PUSH_BARRIER_DIR/s-%s"\n  for _ in $(seq 1 100); do [ "$(find "$MOCK_PUSH_BARRIER_DIR" -maxdepth 1 -name "s-*" | wc -l)" -ge 2 ] && break; sleep 0.02; done\n  find "$MOCK_PUSH_BARRIER_DIR" -maxdepth 1 -type d -name "a-*" | wc -l >> "$MOCK_PUSH_BARRIER_DIR/peaks"\n  rmdir "$MOCK_PUSH_BARRIER_DIR/a-%s"\nfi\necho "push_script %s $*" >> "$MOCK_LOG"\n[ "${MOCK_PUSH_FAIL_ON:-}" = "%s" ] && exit 1 || exit 0\n' "$s" "$s" "$s" "$s" "$s" > "bazel-bin/images/push_push_${s}.sh"
      chmod +x "bazel-bin/images/push_push_${s}.sh"
    elif [[ "$a" == //images:* ]] && { [ -z "${MOCK_BAZEL_FAIL_ON:-}" ] || [[ "$a" != *"$MOCK_BAZEL_FAIL_ON"* ]]; }; then
      s="${a#//images:}"; mkdir -p "bazel-bin/images/$s"
      printf '{"manifests":[{"digest":"sha256:fb-%s"}]}\n' "$s" > "bazel-bin/images/$s/index.json"
    fi
  done
fi
if [ -n "${MOCK_BAZEL_FAIL_ON:-}" ] && [[ "$*" == *"$MOCK_BAZEL_FAIL_ON"* ]]; then exit 1; fi
EOF
  cat > "$d/bin/crane" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
echo "crane $*" >> "$MOCK_LOG"
if [ "${1:-}" = "digest" ]; then
  [ "${MOCK_CRANE_HIT:-false}" = "true" ] && { echo "sha256:cached-digest"; exit 0; }
  [ -n "${MOCK_CRANE_PUSHED_DIGEST:-}" ] && { echo "$MOCK_CRANE_PUSHED_DIGEST"; exit 0; }
  exit 1
fi
EOF
  cat > "$d/bin/docker" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
echo "docker $*" >> "$MOCK_LOG"; mf=""
while [ $# -gt 0 ]; do if [ "$1" = "--metadata-file" ]; then mf="$2"; shift 2; else shift; fi; done
[ -n "$mf" ] && printf '{"containerimage.digest":"sha256:docker-digest"}\n' > "$mf"
EOF
  cat > "$d/bin/node" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
ej='{}'; svc=$(printf '%s' "${SERVICE_JSON:-$ej}" | jq -r '.service // ""')
if [ "${2:-}" = "running" ]; then
  cid=$(( $(wc -l < "$MOCK_LOG" 2>/dev/null || echo 0) + 101 ))
  echo "node running service=${svc} check_id=${cid}" >> "$MOCK_LOG"; echo "check_id=${cid}" >> "$GITHUB_OUTPUT"
else
  echo "node ${2:-} service=${svc} status=${JOB_STATUS:-} digest=${IMAGE_DIGEST:-} check_id=${RESULT_CHECK_ID:-} push=${PUSH_ALLOWED:-} tree=${TREE_SHA:-} steps=${STEPS_JSON:-}" >> "$MOCK_LOG"
fi
EOF
  chmod +x "$d/bin/"*; echo "$d"
}
assert_has() { grep -Fq -- "$1" "$2" || { echo "FAIL: missing '$1' in $2" >&2; cat "$2" >&2; exit 1; }; }
assert_no()  { ! grep -Fq -- "$1" "$2" || { echo "FAIL: unexpected '$1' in $2" >&2; cat "$2" >&2; exit 1; }; }
run_script() { local dir="$1"; shift; (cd "$dir/work" && PATH="$dir/bin:$PATH" MOCK_LOG="$dir/calls.log" HAS_BUILDS=true OWNER=azylman SHA="$SHA" TREE_SHA="$TREE_SHA" FORCE_ALL=false GITHUB_REPOSITORY=azylman/aerial "$@" bash "$SCRIPT"); }

# 1. Multi-service bazel batch: single build + direct push scripts (no bazel run), fallback index.json digests
c1=$(setup_case multi-bazel)
run_script "$c1" env EVENT_NAME=pull_request REF=refs/pull/42/merge PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"},{"service":"haro","image_name":"aerial-haro","type":"bazel"}]'
[ "$(grep -c '^bazel build ' "$c1/calls.log")" -eq 1 ] || { echo "FAIL: expected 1 bazel build" >&2; exit 1; }
assert_has "bazel build --keep_going --remote_download_toplevel //images:eri //images:push_eri //images:haro //images:push_haro" "$c1/calls.log"; assert_no "bazel run" "$c1/calls.log"
assert_has "push_script eri --repository ghcr.io/azylman/aerial-eri --tag tree-${TREE_SHA}" "$c1/calls.log"
assert_has "node result service=eri status=success digest=sha256:fb-eri check_id=101 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"success\"}}" "$c1/calls.log"
assert_has "node result service=haro status=success digest=sha256:fb-haro check_id=102 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"success\"}}" "$c1/calls.log"
# 2. Main push with tree-cache hit
c2=$(setup_case main-cache-hit)
run_script "$c2" env MOCK_CRANE_HIT=true EVENT_NAME=push REF=refs/heads/main PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]'
assert_no "bazel build" "$c2/calls.log"; assert_no "docker buildx build" "$c2/calls.log"
assert_has "crane tag ghcr.io/azylman/aerial-eri:tree-${TREE_SHA} ${SHA}" "$c2/calls.log"; assert_has "node result service=eri status=success digest=sha256:cached-digest" "$c2/calls.log"
# 3. Docker buildx image
c3=$(setup_case docker-buildx)
run_script "$c3" env EVENT_NAME=pull_request REF=refs/pull/42/merge PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"console","image_name":"aerial-console","type":"docker","context":"services/console","file":"services/console/Dockerfile"}]'
assert_has "docker buildx build --file services/console/Dockerfile --metadata-file" "$c3/calls.log"; assert_has "--push services/console" "$c3/calls.log"
assert_has "node result service=console status=success digest=sha256:docker-digest check_id=101 push=true tree=${TREE_SHA} steps={\"image_push\":{\"outcome\":\"success\"}}" "$c3/calls.log"
# 4. Partial batch build failure: healthy eri still pushes with crane digest priority, broken haro fails
c4=$(setup_case partial-build-fail)
set +e; run_script "$c4" env MOCK_BAZEL_FAIL_ON=haro MOCK_CRANE_PUSHED_DIGEST=sha256:pushed-ok EVENT_NAME=pull_request REF=refs/pull/42/merge PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"},{"service":"haro","image_name":"aerial-haro","type":"bazel"}]'; rc=$?; set -e
[ "$rc" -ne 0 ] || { echo "FAIL: expected non-zero exit on partial build failure" >&2; exit 1; }
assert_has "node result service=eri status=success digest=sha256:pushed-ok check_id=101 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"success\"}}" "$c4/calls.log"
assert_has "node result service=haro status=failure digest= check_id=102 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"failure\"}}" "$c4/calls.log"
# 5. Fork PR builds without pushing or invoking build-metadata.cjs
c5=$(setup_case fork-pr)
run_script "$c5" env EVENT_NAME=pull_request REF=refs/pull/99/merge PUSH_ALLOWED=false METADATA_ALLOWED=false MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]'
assert_has "bazel build --keep_going --remote_download_toplevel //images:eri" "$c5/calls.log"; assert_no "//images:push_eri" "$c5/calls.log"; assert_no "bazel run" "$c5/calls.log"; assert_no "push_script" "$c5/calls.log"; assert_no "node " "$c5/calls.log"
# 6. Parallel Bazel pushes: bounded concurrency (peak == 2), failure isolation, single finalization per check
c6=$(setup_case parallel-push-isolation); mkdir -p "$c6/barrier"
set +e; run_script "$c6" env PUSH_CONCURRENCY=2 MOCK_PUSH_BARRIER_DIR="$c6/barrier" MOCK_PUSH_FAIL_ON=haro EVENT_NAME=pull_request REF=refs/pull/42/merge PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"},{"service":"haro","image_name":"aerial-haro","type":"bazel"},{"service":"coven","image_name":"aerial-coven","type":"bazel"}]'; rc=$?; set -e
[ "$rc" -ne 0 ] || { echo "FAIL: expected non-zero exit on parallel push failure" >&2; exit 1; }
[ "$(sort -nr "$c6/barrier/peaks" | head -n 1)" -eq 2 ] || { echo "FAIL: expected peak concurrency == 2" >&2; cat "$c6/barrier/peaks" >&2; exit 1; }
[ "$(grep -c '^node result ' "$c6/calls.log")" -eq 3 ] || { echo "FAIL: expected exactly 3 node result calls" >&2; cat "$c6/calls.log" >&2; exit 1; }
assert_has "node result service=eri status=success digest=sha256:fb-eri check_id=101 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"success\"}}" "$c6/calls.log"
assert_has "node result service=haro status=failure digest=sha256:fb-haro check_id=102 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"failure\"}}" "$c6/calls.log"
assert_has "node result service=coven status=success digest=sha256:fb-coven check_id=103 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"success\"}}" "$c6/calls.log"
echo "✅ All test-ci-push-images.sh checks passed."
