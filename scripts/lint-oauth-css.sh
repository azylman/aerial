#!/usr/bin/env bash
set -euo pipefail

resolve_runfile() {
  local rel="$1"
  if [ -e "$rel" ]; then
    printf '%s\n' "$rel"
  elif [ -n "${TEST_SRCDIR:-}" ] && [ -e "$TEST_SRCDIR/$rel" ]; then
    printf '%s\n' "$TEST_SRCDIR/$rel"
  elif [ -n "${TEST_SRCDIR:-}" ] && [ -e "$TEST_SRCDIR/${TEST_WORKSPACE:-_main}/$rel" ]; then
    printf '%s\n' "$TEST_SRCDIR/${TEST_WORKSPACE:-_main}/$rel"
  else
    echo "runfile not found: $rel" >&2
    exit 1
  fi
}

LINT_BIN="$(resolve_runfile "$AERIAL_UI_LINT_BIN")"
CSS_FILE="$(resolve_runfile "$OAUTH_DIST_DIR/oauth.css")"
TMP_ROOT="$(mktemp -d)"
trap 'rm -rf "$TMP_ROOT"' EXIT

BAZEL_BINDIR="${BAZEL_BINDIR:-.}" exec "$LINT_BIN" --root "$TMP_ROOT" --dist "$CSS_FILE" --skip-go
