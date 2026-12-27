#!/usr/bin/env bash
set -euo pipefail

BASE_REV="" HEAD_REV="HEAD" FORCE_ALL=0 SINGLE_ARCH=0 MODE_FILE=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --base) BASE_REV="${2:-}"; shift 2 ;;
    --head) HEAD_REV="${2:-}"; shift 2 ;;
    --force-all) FORCE_ALL=1; shift ;;
    --single-arch) SINGLE_ARCH=1; shift ;;
    --mode-file) MODE_FILE="${2:-}"; shift 2 ;;
    --help|-h) echo "Usage: $0 [--base <rev>] [--head <rev>] [--force-all] [--single-arch] [--mode-file <path>]"; exit 0 ;;
    *) echo "Unknown argument: $1" >&2; exit 2 ;;
  esac
done

ALL_QUERY='kind("oci_image", //images:all) - filter("_image$", //images:all)'
[ "$SINGLE_ARCH" -eq 1 ] && ALL_QUERY='kind("^oci_image rule$", //images:all)'

filter_targets() {
  if [ "$SINGLE_ARCH" -eq 1 ]; then grep -E '^//images:' | sort -u || true
  else grep -E '^//images:' | grep -Ev '_image$' | sort -u || true; fi
}

write_mode() { [ -z "$MODE_FILE" ] || printf '%s\n' "$1" > "$MODE_FILE"; }
emit_all() { local all_out; all_out=$(bazel query "$ALL_QUERY"); write_mode "full"; printf '%s\n' "$all_out" | filter_targets; }

ZERO_SHA="0000000000000000000000000000000000000000"
GLOBAL_WIRING_RE='^(images/BUILD\.bazel|build/.*\.bzl|MODULE\.bazel(\.lock)?|go\.(mod|sum)|pnpm-(lock\.yaml|workspace\.yaml)|\.bazel(rc|version))$'

if [ "$FORCE_ALL" -eq 1 ] || [ -z "$BASE_REV" ] || [ "$BASE_REV" = "$ZERO_SHA" ]; then
  emit_all; exit 0
fi
BASE_SHA=$(git rev-parse --verify "${BASE_REV}^{commit}" 2>/dev/null) || { emit_all; exit 0; }
HEAD_SHA=$(git rev-parse --verify "${HEAD_REV}^{commit}" 2>/dev/null) || { emit_all; exit 0; }
CHANGED=$(git diff --name-only --no-renames "${BASE_SHA}..${HEAD_SHA}" 2>/dev/null) || { emit_all; exit 0; }
[ -n "$CHANGED" ] || { emit_all; exit 0; }

if printf '%s\n' "$CHANGED" | grep -Eq "$GLOBAL_WIRING_RE"; then
  if printf '%s\n' "$CHANGED" | grep -qx '\.bazelversion'; then
    emit_all; exit 0
  fi
  if command -v target-determinator >/dev/null 2>&1; then
    if TD_OUT=$(target-determinator --targets="$ALL_QUERY" --nocache_results --delete-cached-worktree "$BASE_SHA"); then
      write_mode "target-determinator"
      printf '%s\n' "$TD_OUT" | filter_targets
      exit 0
    fi
    echo "WARNING: target-determinator failed; falling back to //images:all." >&2
  else
    echo "WARNING: target-determinator not found on PATH; falling back to //images:all." >&2
  fi
  emit_all; exit 0
fi

PKG_PATTERNS=() ROOT_SRCS_LOADED=0 ROOT_SRCS=""
while IFS= read -r f; do
  [ -n "$f" ] || continue
  dir=$(dirname "$f"); matched=0
  while [ "$dir" != "." ] && [ "$dir" != "/" ]; do
    if [ -f "${dir}/BUILD.bazel" ] || [ -f "${dir}/BUILD" ]; then
      PKG_PATTERNS+=("//${dir}:*"); matched=1; break
    fi
    dir=$(dirname "$dir")
  done
  if [ "$matched" -eq 0 ] && { [ -f "BUILD.bazel" ] || [ -f "BUILD" ]; }; then
    if [ "$f" = "BUILD.bazel" ] || [ "$f" = "BUILD" ]; then
      PKG_PATTERNS+=("//:*")
    elif [ -f "$f" ]; then
      if [ "$ROOT_SRCS_LOADED" -eq 0 ]; then
        ROOT_SRCS=$(bazel query 'kind("source file", //:*)' 2>/dev/null || true); ROOT_SRCS_LOADED=1
      fi
      printf '%s\n' "$ROOT_SRCS" | grep -Fqx "//:${f}" && PKG_PATTERNS+=("//:${f}")
    elif ! printf '%s\n' "$f" | grep -Eq '^(docs/|rules/|\.agents/|\.github/|k8s/|[^/]+\.md$)'; then
      PKG_PATTERNS+=("//:*")
    fi
  fi
done <<< "$CHANGED"

write_mode "rdeps"
[ "${#PKG_PATTERNS[@]}" -gt 0 ] || exit 0
mapfile -t UNIQ_PATTERNS < <(printf '%s\n' "${PKG_PATTERNS[@]}" | sort -u)
QUERY_EXPR="${UNIQ_PATTERNS[0]}"
for pat in "${UNIQ_PATTERNS[@]:1}"; do QUERY_EXPR="${QUERY_EXPR} + ${pat}"; done
RDEPS_QUERY="kind(\"oci_image\", rdeps(//images:all, ${QUERY_EXPR})) - filter(\"_image\$\", //images:all)"
[ "$SINGLE_ARCH" -eq 1 ] && RDEPS_QUERY="kind(\"^oci_image rule\$\", rdeps(//images:all, ${QUERY_EXPR}))"
if QUERY_OUT=$(bazel query "$RDEPS_QUERY"); then
  printf '%s\n' "$QUERY_OUT" | filter_targets
else
  echo "WARNING: bazel rdeps query failed; falling back to //images:all." >&2
  emit_all
fi
