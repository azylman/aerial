#!/usr/bin/env bash
# Deterministic design-system CSS, HTML, TSX, and Go guard powered by aerial-ui-lint.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

LINT_ARGS=(--root "$REPO_ROOT")

# Include compiled CSS outputs for the dist gate when present.
for dist_path in \
  "$REPO_ROOT/web/ui/oauth-dist/oauth.css" \
  "$REPO_ROOT/web/site/dist"; do
  if [ -e "$dist_path" ]; then
    LINT_ARGS+=(--dist "$dist_path")
  fi
done

# 1. Explicit binary override (used by Bazel sh_test and CI test harnesses).
if [ -n "${AERIAL_UI_LINT_BIN:-}" ]; then
  if [ -x "$AERIAL_UI_LINT_BIN" ]; then
    BAZEL_BINDIR="${BAZEL_BINDIR:-.}" exec "$AERIAL_UI_LINT_BIN" "${LINT_ARGS[@]}" "$@"
  fi
  # Resolve Bazel runfiles path when running inside sh_test.
  if [ -n "${TEST_SRCDIR:-}" ] && [ -x "$TEST_SRCDIR/${TEST_WORKSPACE:-_main}/$AERIAL_UI_LINT_BIN" ]; then
    BAZEL_BINDIR="${BAZEL_BINDIR:-.}" exec "$TEST_SRCDIR/${TEST_WORKSPACE:-_main}/$AERIAL_UI_LINT_BIN" "${LINT_ARGS[@]}" "$@"
  fi
  echo "🚨 [Aerial Verify] AERIAL_UI_LINT_BIN is not executable: $AERIAL_UI_LINT_BIN" >&2
  exit 1
fi

# 2. Local built @azylman/aerial-ui package with workspace node_modules.
LOCAL_CLI="$REPO_ROOT/web/ui/dist-pkg/dist/cli/lint.mjs"
if [ -f "$LOCAL_CLI" ] && [ -d "$REPO_ROOT/web/ui/node_modules/typescript" ]; then
  exec node "$LOCAL_CLI" "${LINT_ARGS[@]}" "$@"
fi

# 3. Globally or locally installed aerial-ui-lint binary.
# Inside the aerial monorepo, bypass the prebuilt global binary when local lint,
# token, or icon sources are modified so PRs always validate their own rules.
SKIP_GLOBAL_LINT=0
if [ -d "$REPO_ROOT/web/ui/src/lint" ] && command -v git >/dev/null 2>&1; then
  LINT_WATCH_PATHS=(
    "web/ui/src/lint/"
    "web/ui/scripts/build-pkg.mjs"
    "web/theme/aerial-tokens.css"
    "web/ui/src/styles/theme.css"
    "web/ui/src/components/Icon/Icon.tsx"
  )
  if [ -n "$(git -C "$REPO_ROOT" status --porcelain -- "${LINT_WATCH_PATHS[@]}" 2>/dev/null || true)" ]; then
    SKIP_GLOBAL_LINT=1
  elif git -C "$REPO_ROOT" rev-parse --verify origin/main >/dev/null 2>&1 && \
       [ -n "$(git -C "$REPO_ROOT" diff --name-only origin/main...HEAD -- "${LINT_WATCH_PATHS[@]}" 2>/dev/null || true)" ]; then
    SKIP_GLOBAL_LINT=1
  fi
fi

if [ "$SKIP_GLOBAL_LINT" -eq 0 ] && command -v aerial-ui-lint >/dev/null 2>&1; then
  exec aerial-ui-lint "${LINT_ARGS[@]}" "$@"
fi

# 4. Hermetic Bazel fallback (works in CI without pnpm install).
if command -v bazel >/dev/null 2>&1; then
  BAZEL_ARGS=()
  if [ -n "${BAZEL_OUTPUT_BASE:-}" ]; then
    BAZEL_ARGS+=("--output_base=$BAZEL_OUTPUT_BASE")
  elif [ -n "${BAZEL_SLOT_DIR:-}" ]; then
    BAZEL_ARGS+=("--output_base=$BAZEL_SLOT_DIR")
  fi
  cd "$REPO_ROOT"
  exec bazel ${BAZEL_ARGS[@]+"${BAZEL_ARGS[@]}"} run //web/ui:aerial_ui_lint -- "${LINT_ARGS[@]}" "$@"
fi

echo "🚨 [Aerial Verify] aerial-ui-lint is not available (set AERIAL_UI_LINT_BIN, install @azylman/aerial-ui, or install bazel)." >&2
exit 1
