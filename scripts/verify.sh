#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)" && cd "$REPO_ROOT"
export PATH="$(go env GOPATH 2>/dev/null || echo "$HOME/go")/bin:$PATH"
MODE="full"
for arg in "$@"; do
    case "$arg" in
        --staged) MODE="staged" ;;
        --help|-h) echo "Usage: $0 [--staged]"; exit 0 ;;
        *) echo "🚨 [Aerial Verify] Unknown flag: $arg" >&2; exit 1 ;;
    esac
done
if [ "$MODE" = "staged" ]; then
    CHANGED=$(git diff --cached --no-renames --name-only 2>/dev/null || true)
    [ -z "$CHANGED" ] && { echo "✅ [Aerial Verify] Nothing staged."; exit 0; }
    for f in $CHANGED; do case "$f" in *.go) [ -f "$f" ] && gofmt -w "$f" && git add "$f" ;; esac; done
fi
unf=$(gofmt -l . 2>/dev/null || true)
[ -z "$unf" ] || { echo "🚨 [Aerial Verify] Unformatted Go files: $unf" >&2; exit 1; }
if command -v buildifier >/dev/null 2>&1; then
    bzl=$(git ls-files '*.bazel' '*.bzl' 2>/dev/null || true)
    # shellcheck disable=SC2086
    [ -n "$bzl" ] && buildifier -mode=check -lint=warn $bzl
fi
if command -v gazelle >/dev/null 2>&1; then gazelle -mode=diff; else bazel run //:gazelle -- -mode=diff; fi
"$REPO_ROOT/scripts/sync-go-deadcode-targets.sh" --check
bazel run //scripts/code-health -- -root "$REPO_ROOT" -baseline "$REPO_ROOT/.code-health-baseline.json"
bazel test --keep_going --test_tag_filters=go-lint //...
cov_rc=0
rm -rf "$(bazel info bazel-testlogs)" bazel-testlogs 2>/dev/null || true
cov_tag_filters="-go-lint"
[ -x /usr/bin/google-chrome ] || cov_tag_filters="${cov_tag_filters},-requires-chrome"
bazel coverage --combined_report=lcov --keep_going --instrumentation_filter="^//(services|mcp|pkg|scripts|images|evals|rrsi)[/:]" --test_tag_filters="$cov_tag_filters" //... || cov_rc=1
lcov_report="$(bazel info output_path)/_coverage/_coverage_report.dat"
[ -f "$lcov_report" ] || { echo "🚨 [Aerial Verify] No combined LCOV report produced." >&2; exit 1; }
awk -f "$REPO_ROOT/scripts/lib/coverage-gate.awk" "$lcov_report"
[ "$cov_rc" -eq 0 ] || { echo "🚨 [Aerial Verify] One or more test targets failed." >&2; exit 1; }
if [ "$MODE" = "full" ] || printf '%s\n' "${CHANGED:-}" | grep -Eq '^(web/site/|web/theme/)'; then
    bazel build //web/site:dist
fi
if [ "$MODE" = "staged" ] && git diff --quiet 2>/dev/null; then
    tree_sha=$(git write-tree 2>/dev/null || true); git_dir=$(git rev-parse --git-dir 2>/dev/null || true)
    [ -n "$git_dir" ] && [ -n "$tree_sha" ] && printf '%s\n' "$tree_sha" > "$git_dir/.aerial-verified-tree"
fi
echo "✅ [Aerial Verify] $MODE verification passed."
