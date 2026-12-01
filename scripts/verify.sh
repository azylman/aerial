#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)" && cd "$REPO_ROOT"
export PATH="$(go env GOPATH 2>/dev/null || echo "$HOME/go")/bin:$HOME/go/bin:${GOPATH:-$HOME/go}/bin:$PATH"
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
unf=$(gofmt -l . 2>/dev/null | grep -v -E '(^|/)vendor/' || true)
[ -z "$unf" ] || { echo "🚨 [Aerial Verify] Unformatted Go files: $unf" >&2; exit 1; }
if command -v buildifier >/dev/null 2>&1; then
    bzl=$(git ls-files '*.bazel' '*.bzl' 2>/dev/null || true)
    # shellcheck disable=SC2086
    [ -n "$bzl" ] && buildifier -mode=check -lint=warn $bzl
fi
if command -v gazelle >/dev/null 2>&1; then gazelle -mode=diff; else bazel run //:gazelle -- -mode=diff; fi
for f in rules/*/*.md rules/*/*/*.md GEMINI.md AGENTS.md; do [ -f "$f" ] && [ "$(wc -c < "$f")" -gt 23040 ] && { echo "🚨 [Aerial Verify] $f exceeds 23040 bytes" >&2; exit 1; }; done
bazel run //scripts/code-health -- -root "$REPO_ROOT" -baseline "$REPO_ROOT/.code-health-baseline.json"
GOTOOLCHAIN="${GOTOOLCHAIN:-go1.27.3}" golangci-lint run --concurrency "${AERIAL_LINT_CONCURRENCY:-4}" --allow-parallel-runners --config "$REPO_ROOT/.golangci.yml" ./...
dc=$(deadcode -test -filter="^github\.com/azylman/aerial/" ./...)
[ -z "$dc" ] || { echo "🚨 [Aerial Verify] Unreachable code detected: $dc" >&2; exit 1; }
sh_tests=$(bazel query "kind('sh_test rule', //...)")
# shellcheck disable=SC2086
[ -n "$sh_tests" ] && bazel test $sh_tests
rm -rf bazel-testlogs && cov_rc=0
cov_extra_args=()
[ -x /usr/bin/google-chrome ] || cov_extra_args+=(--test_tag_filters=-requires-chrome)
bazel coverage --keep_going --instrumentation_filter="^//(services|mcp|pkg|scripts|images|evals)[/:]" "${cov_extra_args[@]}" //... || cov_rc=1
cov_files=$(find bazel-testlogs/ -name "coverage.dat"); [ -n "$cov_files" ] || { echo "🚨 [Aerial Verify] No coverage files produced." >&2; exit 1; }
# shellcheck disable=SC2086
awk -v mode=full -f "$REPO_ROOT/scripts/lib/coverage-gate.awk" $cov_files
[ "$cov_rc" -eq 0 ] || { echo "🚨 [Aerial Verify] One or more test targets failed." >&2; exit 1; }
if [ "$MODE" = "staged" ] && git diff --quiet 2>/dev/null; then
    tree_sha=$(git write-tree 2>/dev/null || true); git_dir=$(git rev-parse --git-dir 2>/dev/null || true)
    [ -n "$git_dir" ] && [ -n "$tree_sha" ] && printf '%s\n' "$tree_sha" > "$git_dir/.aerial-verified-tree"
fi
echo "✅ [Aerial Verify] $MODE verification passed."
