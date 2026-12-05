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

LABELS=()
while IFS= read -r f; do
  [ -n "$f" ] || continue
  dir=$(dirname "$f"); matched=0
  while [ "$dir" != "." ] && [ "$dir" != "/" ]; do
    if [ -f "${dir}/BUILD.bazel" ] || [ -f "${dir}/BUILD" ]; then
      rel="${f#"${dir}/"}"
      if [ -f "$f" ]; then LABELS+=("//${dir}:${rel}")
      elif [ -f "${dir}/BUILD.bazel" ]; then LABELS+=("//${dir}:BUILD.bazel")
      else LABELS+=("//${dir}:BUILD"); fi
      matched=1; break
    fi
    dir=$(dirname "$dir")
  done
  if [ "$matched" -eq 0 ] && { [ -f "BUILD.bazel" ] || [ -f "BUILD" ]; }; then
    if [ -f "$f" ]; then LABELS+=("//:${f}")
    elif ! printf '%s\n' "$f" | grep -Eq '^(docs/|rules/|\.agents/|\.github/|k8s/|[^/]+\.md$)'; then
      [ -f "BUILD.bazel" ] && LABELS+=("//:BUILD.bazel") || LABELS+=("//:BUILD")
    fi
  fi
done <<< "$CHANGED"

[ "${#LABELS[@]}" -gt 0 ] || exit 0
mapfile -t UNIQ_LABELS < <(printf '%s\n' "${LABELS[@]}" | sort -u)
SET_ARG="${UNIQ_LABELS[*]}"
if QUERY_OUT=$(bazel query "kind(go_test, rdeps(//services/eri/pkg/restatetest/... + //services/eri/pkg/queue/..., set(${SET_ARG})))"); then
  printf '%s\n' "$QUERY_OUT" | grep -E '^//services/eri/pkg/(restatetest|queue)' | sort -u || true
else
  echo "WARNING: bazel rdeps query failed; falling back to all Restate integration tests." >&2
  emit_fallback
fi
