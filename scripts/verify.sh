#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)" && cd "$REPO_ROOT"
export PATH="$(go env GOPATH 2>/dev/null || echo "$HOME/go")/bin:$HOME/go/bin:${GOPATH:-$HOME/go}/bin:$PATH"
. "$REPO_ROOT/scripts/lib/hermetic-go-env.sh"
MODE="full"; BASE_REF=""; LINT_ONLY=0; TESTS_ONLY=0
while [ $# -gt 0 ]; do
    case "$1" in
        --staged) MODE="staged"; BASE_REF="" ;; --full) MODE="full"; BASE_REF="" ;;
        --base) [ $# -ge 2 ] && [ -n "${2:-}" ] || { echo "🚨 [Aerial Verify] --base requires a git ref." >&2; exit 1; }; MODE="diff"; BASE_REF="$2"; shift ;;
        --lint-only) LINT_ONLY=1 ;; --tests-only) TESTS_ONLY=1 ;;
        *) echo "🚨 [Aerial Verify] Unknown flag: $1" >&2; exit 1 ;;
    esac; shift
done
[ "$LINT_ONLY" -eq 1 ] && [ "$TESTS_ONLY" -eq 1 ] && { echo "🚨 [Aerial Verify] --lint-only and --tests-only are mutually exclusive." >&2; exit 1; }
RUN_LINT=$((1 - TESTS_ONLY)); RUN_TESTS=$((1 - LINT_ONLY))
CHANGED_FILES=""
if [ "$MODE" = "staged" ]; then
    CHANGED_FILES=$(git diff --cached --no-renames --name-only 2>/dev/null || true)
    [ -z "$CHANGED_FILES" ] && { echo "✅ [Aerial Verify] Nothing staged."; exit 0; }
elif [ "$MODE" = "diff" ]; then
    if git rev-parse --verify "$BASE_REF" >/dev/null 2>&1 && CHANGED_FILES=$(git diff --no-renames --name-only "${BASE_REF}...HEAD" 2>/dev/null); then :
    else echo "⚠️ [Aerial Verify] Cannot diff against '$BASE_REF'; falling back to full mode." >&2; MODE="full"; fi
fi
NEEDS_BAZEL=0
if [ "$MODE" = "full" ] || echo "$CHANGED_FILES" | grep -q -E '(\.go$|^go\.(mod|sum)$|^MODULE\.bazel|\.(bazel|bzl)$|^(build|scripts|testdata|images|web/theme|services|mcp|pkg|evals|k8s|rules|\.agents|\.github)/|^\.bazel(rc|version)$|^\.golangci\.ya?ml$|^\.code-health-baseline\.json$|(^|/)(package\.json|Cargo\.toml|pyproject\.toml)$)'; then NEEDS_BAZEL=1; ensure_bazel_downloader_config "$REPO_ROOT"; if [ "$RUN_LINT" -eq 1 ]; then ensure_bazel_build_files "$REPO_ROOT"; stale_build=$({ git diff --name-only -- 'BUILD.bazel' '*/BUILD.bazel' 2>/dev/null; git ls-files --others --exclude-standard -- 'BUILD.bazel' '*/BUILD.bazel' 2>/dev/null; } | sort -u || true); [ -z "$stale_build" ] || { echo "🚨 [Aerial Verify] Stale BUILD.bazel files detected; stage the regenerated files: $stale_build" >&2; exit 1; }; fi; fi
if [ "$RUN_LINT" -eq 1 ]; then
    if [ "$MODE" = "full" ]; then
        unf=$(gofmt -l . 2>/dev/null | grep -v -E '(^|/)vendor/' || true)
        [ -z "$unf" ] || { echo "🚨 [Aerial Verify] Unformatted Go files: $unf" >&2; exit 1; }
    else
        go_files=(); for f in $CHANGED_FILES; do case "$f" in *.go) [ -e "$f" ] && go_files+=("$f") ;; esac; done
        if [ ${#go_files[@]} -gt 0 ]; then
            unf=$(gofmt -l "${go_files[@]}" 2>/dev/null | grep -v -E '(^|/)vendor/' || true)
            if [ "$MODE" = "staged" ]; then [ -n "$unf" ] && for f in $unf; do gofmt -w "$f" && git add "$f"; done
            else [ -z "$unf" ] || { echo "🚨 [Aerial Verify] Unformatted Go files: $unf" >&2; exit 1; }; fi
        fi
    fi
    if command -v buildifier >/dev/null 2>&1; then
        if [ "$MODE" = "full" ]; then bzl=$(git ls-files '*.bazel' '*.bzl' 2>/dev/null || true); [ -n "$bzl" ] && buildifier -mode=check -lint=warn $bzl
        else bzl_files=(); while IFS= read -r f; do case "$f" in *.bazel|*.bzl) [ -f "$f" ] && bzl_files+=("$f") ;; esac; done < <(printf '%s\n%s\n' "$CHANGED_FILES" "$(git diff --name-only -- '*.bazel' '*.bzl' 2>/dev/null || true)" | sort -u); [ ${#bzl_files[@]} -gt 0 ] && buildifier -mode=check -lint=warn "${bzl_files[@]}"; fi
    fi
    for f in rules/*/*.md rules/*/*/*.md GEMINI.md AGENTS.md; do [ -f "$f" ] && [ "$(wc -c < "$f")" -gt 23040 ] && { echo "🚨 [Aerial Verify] $f exceeds 23040 bytes" >&2; exit 1; }; done
    [ -x scripts/check-cnpg-immutability.sh ] && ./scripts/check-cnpg-immutability.sh "$REPO_ROOT"
    [ "$NEEDS_BAZEL" -eq 1 ] && bazel run //scripts/code-health -- -root "$REPO_ROOT" -baseline "$REPO_ROOT/.code-health-baseline.json"
fi
COV_MODE="$MODE"; TARGET_PKGS=""; MODS=""; LINT_ARGS=""; SH_TESTS=""; TEST_TARGETS=""
if [ "$MODE" = "full" ] || echo "$CHANGED_FILES" | grep -q -E '(^\.golangci\.ya?ml|^scripts/|^go\.(mod|sum)$|^build/|^MODULE\.bazel|^\.github/|^\.bazelrc$|^\.bazelversion$|^BUILD\.bazel$|^rules/|^\.agents/|^testdata/)'; then
    COV_MODE="full"; [ "$RUN_LINT" -eq 1 ] && { MODS=$(discover_go_services); LINT_ARGS=$(for m in $MODS; do printf './%s/... ' "$m"; done); }
    [ "$RUN_TESTS" -eq 1 ] && { SH_TESTS=$(bazel query "kind('sh_test rule', //...)"); TEST_TARGETS=$(bazel query "kind('go_test rule', //...)"); }
else
    b_pkgs=()
    for f in $CHANGED_FILES; do
        case "$f" in *.go) TARGET_PKGS="$TARGET_PKGS $(dirname "$f")" ;; esac
        d=$(dirname "$f")
        while [ -n "$d" ] && [ "$d" != "." ] && [ "$d" != "/" ]; do [ -f "$d/BUILD.bazel" ] && { b_pkgs+=("//${d}:all"); break; }; d=$(dirname "$d"); done
    done
    if [ ${#b_pkgs[@]} -gt 0 ]; then
        RDEPS=$(bazel query "rdeps(//..., set($(printf '%s ' "${b_pkgs[@]}")))")
        if [ -n "$RDEPS" ]; then
            if [ "$RUN_LINT" -eq 1 ]; then
                r_raw=$(bazel query "kind('go_library|go_binary|go_test', set($RDEPS))")
                r_pkgs=$(printf '%s\n' "$r_raw" | grep -E '^//(pkg|services|mcp|scripts|evals)/' | sed -E 's#^//([^:]+):.*#\1#' | sort -u || true)
                LINT_ARGS=$(for p in $r_pkgs; do printf './%s ' "$p"; done); MODS=$(for p in $r_pkgs; do case "$p" in pkg|pkg/*) echo pkg;; services/*|mcp/*|scripts/*|evals/*) echo "$p" | cut -d/ -f1,2;; esac; done | sort -u)
            fi
            [ "$RUN_TESTS" -eq 1 ] && { SH_TESTS=$(bazel query "kind('sh_test rule', set($RDEPS))"); TEST_TARGETS=$(bazel query "kind('go_test rule', set($RDEPS))"); }
        fi
    fi
fi
if [ "$RUN_LINT" -eq 1 ]; then
    lint_pid=""; dc_pid=""; lint_rc=0; dc_rc=0
    # shellcheck disable=SC2086
    [ -n "$LINT_ARGS" ] && { GOTOOLCHAIN="${GOTOOLCHAIN:-go1.27.3}" golangci-lint run --concurrency "${AERIAL_LINT_CONCURRENCY:-4}" --allow-parallel-runners --config "$REPO_ROOT/.golangci.yml" $LINT_ARGS & lint_pid=$!; }
    # shellcheck disable=SC2086
    [ -x scripts/check-deadcode.sh ] && [ -n "$MODS" ] && { ./scripts/check-deadcode.sh $MODS & dc_pid=$!; }
    [ -n "$lint_pid" ] && { wait "$lint_pid" || lint_rc=$?; }; [ -n "$dc_pid" ] && { wait "$dc_pid" || dc_rc=$?; }; [ "$lint_rc" -eq 0 ] && [ "$dc_rc" -eq 0 ] || exit 1
fi
if [ "$RUN_TESTS" -eq 1 ]; then
    # shellcheck disable=SC2086
    [ -n "$SH_TESTS" ] && bazel test $SH_TESTS
    if [ -n "$TEST_TARGETS" ]; then
        rm -rf bazel-testlogs && cov_status=0
        # shellcheck disable=SC2086
        bazel coverage --keep_going --instrumentation_filter="^//(services|mcp|pkg|scripts|images|evals)[/:]" $TEST_TARGETS || cov_status=1
        cov_files=$(find bazel-testlogs/ -name "coverage.dat"); [ -n "$cov_files" ] || { echo "🚨 [Aerial Verify] No coverage files produced." >&2; exit 1; }
        # shellcheck disable=SC2086
        awk -v mode="$COV_MODE" -v filter="$TARGET_PKGS" -f "$REPO_ROOT/scripts/lib/coverage-gate.awk" $cov_files || exit 1
        [ "$cov_status" -eq 0 ] || { echo "🚨 [Aerial Verify] One or more test targets failed." >&2; exit 1; }
    fi
fi
if [ "$RUN_LINT" -eq 1 ] && [ "$RUN_TESTS" -eq 1 ] && { [ "$MODE" = "full" ] || echo "$CHANGED_FILES" | grep -q -E "^services/console/(ui|static)/"; }; then
    [ -f services/console/ui/playwright.config.ts ] && command -v npm >/dev/null 2>&1 && command -v go >/dev/null 2>&1 && \
        { ! (cd services/console/ui && node -e "require('@playwright/test').chromium.launch().then(b => b.close()).catch(() => process.exit(1))" >/dev/null 2>&1) || (cd services/console/ui && npm run --silent build && npm run --silent e2e); }
fi
if [ "$MODE" = "staged" ] && [ "$RUN_LINT" -eq 1 ] && [ "$RUN_TESTS" -eq 1 ] && git diff --quiet 2>/dev/null; then
    tree_sha=$(git write-tree 2>/dev/null || true); git_dir=$(git rev-parse --git-dir 2>/dev/null || true)
    [ -n "$git_dir" ] && [ -n "$tree_sha" ] && printf '%s\n' "$tree_sha" > "$git_dir/.aerial-verified-tree"
fi
echo "✅ [Aerial Verify] $MODE verification passed."
