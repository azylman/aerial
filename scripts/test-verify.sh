#!/usr/bin/env bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COV_AWK="$REPO_ROOT/scripts/lib/coverage-gate.awk"
TMPDIR_TEST="$(mktemp -d)"
trap 'rm -rf "$TMPDIR_TEST"' EXIT

pass() { echo "PASS: $1"; }
fail() { echo "FAIL: $1" >&2; exit 1; }

# 1. coverage-gate.awk unit tests
COV_FILE="$TMPDIR_TEST/coverage.dat"
printf 'mode: set\ngithub.com/azylman/aerial/pkg/good/good.go:1.1,10.2 10 1\ngithub.com/azylman/aerial/pkg/bad/bad.go:1.1,10.2 10 0\n' > "$COV_FILE"

! awk -v mode="full" -v filter="pkg/good" -f "$COV_AWK" "$COV_FILE" 2>/dev/null \
    && pass "coverage-gate.awk full mode enforces all packages" || fail "full mode should fail"
awk -v mode="staged" -v filter="pkg/good" -f "$COV_AWK" "$COV_FILE" \
    && pass "coverage-gate.awk staged mode respects filter" || fail "staged mode should pass"
awk -v mode="diff" -v filter="pkg/good" -f "$COV_AWK" "$COV_FILE" \
    && pass "coverage-gate.awk diff mode respects filter" || fail "diff mode should pass"
! awk -v mode="diff" -v filter="pkg/bad" -f "$COV_AWK" "$COV_FILE" 2>/dev/null \
    && pass "coverage-gate.awk diff mode fails on uncovered filtered package" || fail "diff bad should fail"
awk -v mode="diff" -v filter="" -f "$COV_AWK" "$COV_FILE" \
    && pass "coverage-gate.awk diff mode with empty filter skips per-package floor" || fail "diff empty filter should pass"

# 2. verify.sh flag validation & hermetic scoping tests
SANDBOX="$TMPDIR_TEST/repo"
mkdir -p "$SANDBOX/scripts/lib" "$SANDBOX/docs" "$SANDBOX/pkg/a" "$SANDBOX/bin"
cp "$REPO_ROOT/scripts/verify.sh" "$SANDBOX/scripts/verify.sh"
cp "$COV_AWK" "$SANDBOX/scripts/lib/coverage-gate.awk"; chmod +x "$SANDBOX/scripts/verify.sh"
DISCOVER_LOG="$TMPDIR_TEST/discover.log"; ENSURE_LOG="$TMPDIR_TEST/ensure.log"; DL_CFG_LOG="$TMPDIR_TEST/dl-cfg.log"
printf 'ensure_bazel_downloader_config() { echo "called" >> "%s"; }\nensure_bazel_build_files() { echo "called" >> "%s"; }\ndiscover_go_services() { echo "called" >> "%s"; echo "pkg"; }\n' "$DL_CFG_LOG" "$ENSURE_LOG" "$DISCOVER_LOG" > "$SANDBOX/scripts/lib/hermetic-go-env.sh"

BAZEL_LOG="$TMPDIR_TEST/bazel.log"
printf '#!/usr/bin/env bash\necho "$*" >> "%s"\n[ "${FAIL_BAZEL_QUERY:-0}" = "1" ] && [ "${1:-}" = "query" ] && exit 1\nexit 0\n' "$BAZEL_LOG" > "$SANDBOX/bin/bazel"
chmod +x "$SANDBOX/bin/bazel"

git -C "$SANDBOX" init -q && git -C "$SANDBOX" config user.email "test@example.com" && git -C "$SANDBOX" config user.name "Test"
echo "# init" > "$SANDBOX/docs/README.md" && touch "$SANDBOX/pkg/a/BUILD.bazel"
git -C "$SANDBOX" add . && git -C "$SANDBOX" commit -q -m "base" && git -C "$SANDBOX" branch -M main
echo "updated" >> "$SANDBOX/docs/README.md" && git -C "$SANDBOX" add docs/README.md && git -C "$SANDBOX" commit -q -m "docs only"

! PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --lint-only --tests-only 2>/dev/null && pass "verify.sh rejects mutually exclusive flags" || fail "should reject --lint-only --tests-only"
! PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --base 2>/dev/null && pass "verify.sh rejects --base without ref" || fail "should reject --base without ref"

: > "$BAZEL_LOG"; : > "$ENSURE_LOG"; PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --tests-only --base HEAD~1 >/dev/null
[ ! -s "$BAZEL_LOG" ] && [ ! -s "$ENSURE_LOG" ] && pass "verify.sh --tests-only skips bazel and gazelle on docs-only diff" || fail "unexpected bazel or gazelle call"

: > "$BAZEL_LOG"; : > "$DISCOVER_LOG"; PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --lint-only --base HEAD~1 >/dev/null
[ ! -s "$DISCOVER_LOG" ] && pass "verify.sh --lint-only stays scoped on docs-only diff" || fail "wrongly switched to full mode"

: > "$BAZEL_LOG"
PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --tests-only --base refs/heads/missing >/dev/null 2>&1
grep -q "kind('go_test rule', //...)" "$BAZEL_LOG" && pass "verify.sh unresolvable --base fails closed to full" || fail "should fall back to full"

# 2f. Failing git diff (unrelated orphan branch) fails closed to full mode
git -C "$SANDBOX" checkout -q --orphan orphan-base && git -C "$SANDBOX" rm -rfq . && echo x > "$SANDBOX/x" && git -C "$SANDBOX" add x && git -C "$SANDBOX" commit -q -m "orphan"
git -C "$SANDBOX" checkout -q main
: > "$BAZEL_LOG"
PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --tests-only --base orphan-base >/dev/null 2>&1
grep -q "kind('go_test rule', //...)" "$BAZEL_LOG" && pass "verify.sh failing git diff fails closed to full" || fail "unrelated base should fall back to full"

# 2g. Failing bazel query fails verification instead of skipping tests
echo "package a" > "$SANDBOX/pkg/a/a.go" && git -C "$SANDBOX" add pkg/a/a.go && git -C "$SANDBOX" commit -q -m "add go"
! FAIL_BAZEL_QUERY=1 PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --tests-only --base HEAD~1 >/dev/null 2>&1 \
    && pass "verify.sh fails when bazel query errors" || fail "failing bazel query must not pass"

: > "$ENSURE_LOG"; : > "$DL_CFG_LOG"; PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --tests-only --base HEAD~1 >/dev/null; [ -s "$DL_CFG_LOG" ] && [ ! -s "$ENSURE_LOG" ] && pass "verify.sh --tests-only skips ensure_bazel_build_files" || fail "verify.sh --tests-only should skip ensure_bazel_build_files"
: > "$ENSURE_LOG"; : > "$DL_CFG_LOG"; PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --lint-only --base HEAD~1 >/dev/null; [ -s "$DL_CFG_LOG" ] && [ -s "$ENSURE_LOG" ] && pass "verify.sh --lint-only invokes ensure_bazel_build_files" || fail "verify.sh --lint-only must invoke ensure_bazel_build_files"

# 2h. git mv between packages queries both old and new packages
mkdir -p "$SANDBOX/pkg/b" && touch "$SANDBOX/pkg/b/BUILD.bazel" && git -C "$SANDBOX" add pkg/b/BUILD.bazel && git -C "$SANDBOX" commit -q -m "add b"
git -C "$SANDBOX" mv pkg/a/a.go pkg/b/a.go && git -C "$SANDBOX" commit -q -m "move a to b"
: > "$BAZEL_LOG"
PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --tests-only --base HEAD~1 >/dev/null
grep -q "//pkg/a:all" "$BAZEL_LOG" && grep -q "//pkg/b:all" "$BAZEL_LOG" && pass "verify.sh queries both packages on git mv" || fail "git mv missed source or dest package"

# 2j. Rules and .agents changes do not trigger full-repo fallback
mkdir -p "$SANDBOX/.agents/skills/discord/sample" "$SANDBOX/rules/common"
echo "# skill" > "$SANDBOX/.agents/skills/discord/sample/SKILL.md"; echo "# rule" > "$SANDBOX/rules/common/sample.md"
git -C "$SANDBOX" add .agents/skills/discord/sample/SKILL.md rules/common/sample.md && git -C "$SANDBOX" commit -q -m "rules and skills only"
: > "$BAZEL_LOG"; PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --tests-only --base HEAD~1 >/dev/null
! grep -q "kind('go_test rule', //...)" "$BAZEL_LOG" && pass "verify.sh --tests-only skips full-repo go_test on rules/.agents diff" || fail "rules/.agents diff triggered full-repo go_test"
: > "$DISCOVER_LOG"; PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --lint-only --base HEAD~1 >/dev/null
[ ! -s "$DISCOVER_LOG" ] && pass "verify.sh --lint-only skips discover_go_services on rules/.agents diff" || fail "rules/.agents diff triggered discover_go_services"

# 2i. Trigger-path diff enforces full coverage floor even in diff mode
printf '#!/usr/bin/env bash\nif [ "$1" = "query" ]; then echo "//pkg/bad:bad_test"; elif [ "$1" = "coverage" ]; then mkdir -p bazel-testlogs/bad; cp "%s" bazel-testlogs/bad/coverage.dat; fi\n' "$COV_FILE" > "$SANDBOX/bin/bazel"
chmod +x "$SANDBOX/bin/bazel"
mkdir -p "$SANDBOX/testdata" && echo "{}" > "$SANDBOX/testdata/f.json" && git -C "$SANDBOX" add testdata/f.json && git -C "$SANDBOX" commit -q -m "testdata change"
! PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" --tests-only --base HEAD~1 >/dev/null 2>&1 \
    && pass "verify.sh trigger path enforces full coverage floor" || fail "trigger path must enforce full coverage floor"

# shellcheck source=scripts/lib/test-verify-env.sh
. "$REPO_ROOT/scripts/lib/test-verify-env.sh"
# shellcheck source=scripts/lib/test-verify-lint.sh
. "$REPO_ROOT/scripts/lib/test-verify-lint.sh"
echo "✅ All test-verify.sh checks passed."
