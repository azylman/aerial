#!/usr/bin/env bash
set -euo pipefail

BASE_REV="" HEAD_REV="HEAD"
while [ "$#" -gt 0 ]; do
  case "$1" in
    --base) BASE_REV="${2:-}"; shift 2 ;;
    --head) HEAD_REV="${2:-}"; shift 2 ;;
    --help|-h) echo "Usage: $0 [--base <rev>] [--head <rev>]"; exit 0 ;;
    *) echo "Unknown argument: $1" >&2; exit 2 ;;
  esac
done

emit_fallback() {
  printf '%s\n' "//services/eri/pkg/restatetest/..." "//services/eri/pkg/queue/..."
}

ZERO_SHA="0000000000000000000000000000000000000000"
WIRING_RE='^(build/.*\.bzl|MODULE\.bazel(\.lock)?|go\.(mod|sum)|\.bazel(rc|version)|\.github/workflows/ci\.yml)$'

if [ -z "$BASE_REV" ] || [ "$BASE_REV" = "$ZERO_SHA" ]; then emit_fallback; exit 0; fi
BASE_SHA=$(git rev-parse --verify "${BASE_REV}^{commit}" 2>/dev/null) || { emit_fallback; exit 0; }
HEAD_SHA=$(git rev-parse --verify "${HEAD_REV}^{commit}" 2>/dev/null) || { emit_fallback; exit 0; }
CHANGED=$(git diff --name-only --no-renames "${BASE_SHA}..${HEAD_SHA}" 2>/dev/null) || { emit_fallback; exit 0; }
[ -n "$CHANGED" ] || { emit_fallback; exit 0; }
if printf '%s\n' "$CHANGED" | grep -Eq "$WIRING_RE"; then emit_fallback; exit 0; fi

TERMS=() ROOT_SRCS_LOADED=0 ROOT_SRCS=""
while IFS= read -r f; do
  [ -n "$f" ] || continue
  dir=$(dirname "$f"); matched=0
  while [ "$dir" != "." ] && [ "$dir" != "/" ]; do
    if [ -f "${dir}/BUILD.bazel" ] || [ -f "${dir}/BUILD" ]; then
      TERMS+=("//${dir}:*")
      matched=1; break
    fi
    dir=$(dirname "$dir")
  done
  if [ "$matched" -eq 0 ] && { [ -f "BUILD.bazel" ] || [ -f "BUILD" ]; }; then
    if [ "$f" = "BUILD.bazel" ] || [ "$f" = "BUILD" ]; then
      TERMS+=("//:*")
    elif [ -f "$f" ]; then
      if [ "$ROOT_SRCS_LOADED" -eq 0 ]; then
        ROOT_SRCS=$(bazel query 'kind("source file", //:*)' 2>/dev/null || true); ROOT_SRCS_LOADED=1
      fi
      printf '%s\n' "$ROOT_SRCS" | grep -Fqx "//:${f}" && TERMS+=("//:${f}")
    elif ! printf '%s\n' "$f" | grep -Eq '^(docs/|rules/|\.agents/|\.github/|k8s/|[^/]+\.md$)'; then
      TERMS+=("//:*")
    fi
  fi
done <<< "$CHANGED"

[ "${#TERMS[@]}" -gt 0 ] || exit 0
mapfile -t UNIQ_TERMS < <(printf '%s\n' "${TERMS[@]}" | sort -u)
QUERY_EXPR="${UNIQ_TERMS[0]}"
for t in "${UNIQ_TERMS[@]:1}"; do QUERY_EXPR="${QUERY_EXPR} + ${t}"; done
if QUERY_OUT=$(bazel query "kind(go_test, rdeps(//services/eri/pkg/restatetest/... + //services/eri/pkg/queue/..., ${QUERY_EXPR}))"); then
  printf '%s\n' "$QUERY_OUT" | grep -E '^//services/eri/pkg/(restatetest|queue)' | sort -u || true
else
  echo "WARNING: bazel rdeps query failed; falling back to all Restate integration tests." >&2
  emit_fallback
fi
