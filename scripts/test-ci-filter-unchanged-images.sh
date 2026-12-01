#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd); SCRIPT="$REPO_ROOT/scripts/ci-filter-unchanged-images.sh"
TMP_ROOT=$(mktemp -d); trap 'rm -rf "$TMP_ROOT"' EXIT
TREE_SHA="2222222222222222222222222222222222222222"

setup_case() {
  local d="$TMP_ROOT/$1"; mkdir -p "$d/bin" "$d/work"; : > "$d/calls.log"; : > "$d/github_output"
  cat > "$d/bin/bazel" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
echo "bazel $*" >> "$MOCK_LOG"
if [ "${1:-}" = "build" ]; then
  for a in "$@"; do
    if [[ "$a" == //images:* ]]; then
      s="${a#//images:}"; mkdir -p "bazel-bin/images/$s"
      var="MOCK_LOCAL_DIGEST_${s//-/_}"; dig="${!var:-sha256:local-${s}}"
      printf '{"manifests":[{"digest":"%s"}]}\n' "$dig" > "bazel-bin/images/$s/index.json"
    fi
  done
fi
EOF
  cat > "$d/bin/crane" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
echo "crane $*" >> "$MOCK_LOG"
if [ "${1:-}" = "digest" ]; then
  img="${2#ghcr.io/*/}"; tag="${img#*:}"; key="${img%:*}"; key="${key//-/_}"
  if [ "$tag" = "latest" ]; then var="MOCK_LATEST_${key}"; [ -n "${!var:-}" ] && { echo "${!var}"; exit 0; }; exit 1; fi
  if [[ "$tag" == tree-* ]]; then var="MOCK_TREE_${key}"; [ -n "${!var:-}" ] && { echo "${!var}"; exit 0; }; exit 1; fi
fi
exit 1
EOF
  chmod +x "$d/bin/bazel" "$d/bin/crane"; echo "$d"
}
assert_has() { grep -Fq -- "$1" "$2" || { echo "FAIL: missing '$1' in $2" >&2; cat "$2" >&2; exit 1; }; }
assert_no()  { ! grep -Fq -- "$1" "$2" || { echo "FAIL: unexpected '$1' in $2" >&2; cat "$2" >&2; exit 1; }; }
assert_eq()  { [ "$1" = "$2" ] || { echo "FAIL: expected '$2', got '$1' ($3)" >&2; exit 1; }; }
out_val()    { grep -E "^${1}=" "$2" | tail -n 1 | cut -d= -f2-; }
run_script() { local dir="$1"; shift; (cd "$dir/work" && PATH="$dir/bin:$PATH" MOCK_LOG="$dir/calls.log" GITHUB_OUTPUT="$dir/github_output" OWNER=azylman TREE_SHA="$TREE_SHA" "$@" bash "$SCRIPT"); }

# 1. tree-<TREE_SHA> matches :latest -> filtered out without invoking bazel build
c1=$(setup_case tree-matches-latest)
run_script "$c1" env MOCK_TREE_aerial_eri="sha256:same-eri" MOCK_LATEST_aerial_eri="sha256:same-eri" MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]'
assert_no "bazel build" "$c1/calls.log"
assert_eq "$(out_val matrix "$c1/github_output")" "[]" "c1 matrix"
assert_eq "$(out_val has_builds "$c1/github_output")" "false" "c1 has_builds"

# 2. tree-<TREE_SHA> differs from :latest -> kept without invoking bazel build
c2=$(setup_case tree-differs-latest)
run_script "$c2" env MOCK_TREE_aerial_eri="sha256:new-eri" MOCK_LATEST_aerial_eri="sha256:old-eri" MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]'
assert_no "bazel build" "$c2/calls.log"
assert_eq "$(out_val matrix "$c2/github_output")" '[{"service":"eri","image_name":"aerial-eri","type":"bazel"}]' "c2 matrix"
assert_eq "$(out_val has_builds "$c2/github_output")" "true" "c2 has_builds"

# 3. Cache miss (tree-<TREE_SHA> absent): single batched bazel build; matching filtered, differing/missing kept in order
c3=$(setup_case cache-miss-batched)
run_script "$c3" env MOCK_LATEST_aerial_eri="sha256:local-eri" MOCK_LOCAL_DIGEST_eri="sha256:local-eri" MOCK_LATEST_aerial_haro="sha256:old-haro" MOCK_LOCAL_DIGEST_haro="sha256:new-haro" MOCK_LOCAL_DIGEST_coven="sha256:new-coven" MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"},{"service":"haro","image_name":"aerial-haro","type":"bazel"},{"service":"coven","image_name":"aerial-coven","type":"bazel"}]'
[ "$(grep -c '^bazel build ' "$c3/calls.log")" -eq 1 ] || { echo "FAIL: expected 1 bazel build" >&2; cat "$c3/calls.log" >&2; exit 1; }
assert_has "bazel build --remote_download_toplevel //images:eri //images:haro //images:coven" "$c3/calls.log"
assert_eq "$(out_val matrix "$c3/github_output")" '[{"service":"haro","image_name":"aerial-haro","type":"bazel"},{"service":"coven","image_name":"aerial-coven","type":"bazel"}]' "c3 matrix"
assert_eq "$(out_val has_builds "$c3/github_output")" "true" "c3 has_builds"

# 4. All candidates unchanged across mixed tree-hit and cache-miss -> matrix=[], has_builds=false
c4=$(setup_case all-unchanged)
run_script "$c4" env MOCK_TREE_aerial_eri="sha256:same-eri" MOCK_LATEST_aerial_eri="sha256:same-eri" MOCK_LATEST_aerial_haro="sha256:local-haro" MOCK_LOCAL_DIGEST_haro="sha256:local-haro" MATRIX_JSON='[{"service":"eri","image_name":"aerial-eri","type":"bazel"},{"service":"haro","image_name":"aerial-haro","type":"bazel"}]'
[ "$(grep -c '^bazel build ' "$c4/calls.log")" -eq 1 ] || { echo "FAIL: expected 1 bazel build" >&2; exit 1; }
assert_has "bazel build --remote_download_toplevel //images:haro" "$c4/calls.log"
assert_eq "$(out_val matrix "$c4/github_output")" "[]" "c4 matrix"
assert_eq "$(out_val has_builds "$c4/github_output")" "false" "c4 has_builds"

echo "✅ All test-ci-filter-unchanged-images.sh checks passed."
