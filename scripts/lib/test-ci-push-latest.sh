#!/usr/bin/env bash
# Sourced by scripts/test-ci-push-images.sh: :latest digest-match fast-path tests.

# 7a. PR :latest digest match tags immutable @<ldig> with tree-<tree> and skips push_script
c7a=$(setup_case pr-latest-match)
run_script "$c7a" env MOCK_CRANE_LATEST_DIGEST=sha256:fb-eri EVENT_NAME=pull_request REF=refs/pull/42/merge PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]'
assert_has "crane tag ghcr.io/azylman/aerial-eri@sha256:fb-eri tree-${TREE_SHA}" "$c7a/calls.log"
assert_no "crane tag ghcr.io/azylman/aerial-eri@sha256:fb-eri ${SHA}" "$c7a/calls.log"
assert_no "push_script" "$c7a/calls.log"
assert_has "node result service=eri status=success digest=sha256:fb-eri check_id=101 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"success\"}}" "$c7a/calls.log"

# 7b. Main push :latest digest match tags both tree-<tree> and <sha> and skips push_script
c7b=$(setup_case main-latest-match)
run_script "$c7b" env MOCK_CRANE_LATEST_DIGEST=sha256:fb-eri EVENT_NAME=push REF=refs/heads/main PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]'
assert_has "crane tag ghcr.io/azylman/aerial-eri@sha256:fb-eri tree-${TREE_SHA}" "$c7b/calls.log"
assert_has "crane tag ghcr.io/azylman/aerial-eri@sha256:fb-eri ${SHA}" "$c7b/calls.log"
assert_no "push_script" "$c7b/calls.log"
assert_has "node result service=eri status=success digest=sha256:fb-eri check_id=102 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"success\"}}" "$c7b/calls.log"

# 7c. FORCE_ALL=true bypasses :latest digest fast path and runs push_script
c7c=$(setup_case force-all-bypass)
run_script "$c7c" env FORCE_ALL=true MOCK_CRANE_LATEST_DIGEST=sha256:fb-eri EVENT_NAME=workflow_dispatch REF=refs/heads/main PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]'
assert_has "push_script eri --repository ghcr.io/azylman/aerial-eri --tag tree-${TREE_SHA} --tag ${SHA}" "$c7c/calls.log"
assert_no "crane tag ghcr.io/azylman/aerial-eri@sha256:fb-eri" "$c7c/calls.log"

# 7d. crane tag failure on :latest digest match marks the service failed
c7d=$(setup_case latest-match-tag-fail)
set +e; run_script "$c7d" env MOCK_CRANE_LATEST_DIGEST=sha256:fb-eri MOCK_CRANE_TAG_FAIL=true EVENT_NAME=pull_request REF=refs/pull/42/merge PUSH_ALLOWED=true METADATA_ALLOWED=true MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]'; rc=$?; set -e
[ "$rc" -ne 0 ] || { echo "FAIL: expected non-zero exit on crane tag failure" >&2; exit 1; }
assert_no "push_script" "$c7d/calls.log"
assert_has "node result service=eri status=failure digest=sha256:fb-eri check_id=101 push=true tree=${TREE_SHA} steps={\"cache_push\":{\"outcome\":\"failure\"}}" "$c7d/calls.log"
