# Sourced by scripts/test-verify.sh: hermetic tests for check-deadcode.sh, parallel lint, and scoped buildifier.

EMPTY_HOME="$TMPDIR_TEST/empty-home"
EMPTY_GOPATH="$TMPDIR_TEST/empty-gopath"
mkdir -p "$EMPTY_HOME" "$EMPTY_GOPATH"
DC_SANDBOX="$TMPDIR_TEST/dc-repo"
mkdir -p "$DC_SANDBOX/scripts" "$DC_SANDBOX/bin"
cp "$REPO_ROOT/scripts/check-deadcode.sh" "$DC_SANDBOX/scripts/check-deadcode.sh"
chmod +x "$DC_SANDBOX/scripts/check-deadcode.sh"
DC_LOG="$TMPDIR_TEST/deadcode.log"
cat > "$DC_SANDBOX/bin/go" <<EOF
#!/usr/bin/env bash
[ "\${1:-}" = "env" ] && { echo "$EMPTY_GOPATH"; exit 0; }
[ "\${1:-}" = "list" ] && printf '%s\n' \
    "github.com/azylman/aerial/services/eri/cmd/eri" \
    "github.com/azylman/aerial/services/eri-restate/cmd/eri-restate" \
    "github.com/azylman/aerial/services/haro/cmd/haro"
exit 0
EOF
chmod +x "$DC_SANDBOX/bin/go"

printf '#!/usr/bin/env bash\necho "$*" >> "%s"\n[ -n "${MOCK_DC_OUT:-}" ] && printf "%%s\\n" "$MOCK_DC_OUT"\nexit 0\n' "$DC_LOG" > "$DC_SANDBOX/bin/deadcode"
chmod +x "$DC_SANDBOX/bin/deadcode"

run_dc_test() { HOME="$EMPTY_HOME" GOPATH="$EMPTY_GOPATH" PATH="$DC_SANDBOX/bin:$PATH" "$DC_SANDBOX/scripts/check-deadcode.sh" "$@"; }

# 3a. Multiple modules produce exactly ONE deadcode invocation without -test
: > "$DC_LOG"
run_dc_test pkg services/eri services/haro
[ "$(wc -l < "$DC_LOG")" -eq 1 ] && ! grep -q -- '-test' "$DC_LOG" \
    && pass "check-deadcode.sh batches multiple modules into one invocation without -test" \
    || fail "expected single non-test deadcode invocation, got: $(cat "$DC_LOG")"

# 3b. Single non-pkg service passes only its own main package
: > "$DC_LOG"
run_dc_test services/haro
grep -q "services/haro/cmd/haro" "$DC_LOG" && ! grep -q "services/eri" "$DC_LOG" \
    && pass "check-deadcode.sh single service passes only its own main package" \
    || fail "single service main package mismatch: $(cat "$DC_LOG")"

# 3c. services/eri includes services/eri-restate
: > "$DC_LOG"
run_dc_test services/eri
grep -q "services/eri/cmd/eri" "$DC_LOG" && grep -q "services/eri-restate/cmd/eri-restate" "$DC_LOG" && ! grep -q "services/haro" "$DC_LOG" \
    && pass "check-deadcode.sh services/eri includes services/eri-restate" \
    || fail "services/eri main packages mismatch: $(cat "$DC_LOG")"

# 3d. pkg passes all main packages
: > "$DC_LOG"
run_dc_test pkg
grep -q "services/eri/cmd/eri" "$DC_LOG" && grep -q "services/eri-restate/cmd/eri-restate" "$DC_LOG" && grep -q "services/haro/cmd/haro" "$DC_LOG" \
    && pass "check-deadcode.sh pkg passes all main packages" \
    || fail "pkg did not pass all main packages: $(cat "$DC_LOG")"

# 3e. Allowlisted entries pass while non-allowlisted unreachable functions fail non-zero
MOCK_DC_OUT=$'pkg/pubsub/memory.go:10: unreachable func: Foo\nservices/eri/pkg/queue/checklist_updater.go:20: unreachable func: Bar' \
    run_dc_test pkg services/eri \
    && pass "check-deadcode.sh allows allowlisted entries" || fail "allowlisted entries should pass"
! MOCK_DC_OUT='services/haro/pkg/foo.go:12: unreachable func: DeadHelper' \
    run_dc_test services/haro 2>/dev/null \
    && pass "check-deadcode.sh fails on non-allowlisted unreachable function" || fail "non-allowlisted deadcode should fail"
! MOCK_DC_OUT='services/haro/pkg/foo.go:12: unreachable func: CardSyncSubject' \
    run_dc_test pkg services/haro 2>/dev/null \
    && pass "check-deadcode.sh scopes pkg allowlist strictly to pkg/" || fail "pkg allowlist must not match other modules"

# 4. verify.sh parallel lint failure propagation & scoped buildifier tests
LINT_PAR_LOG="$TMPDIR_TEST/lint-par.log"
printf '#!/usr/bin/env bash\n[ "${1:-}" = "env" ] && echo "%s"\nexit 0\n' "$EMPTY_GOPATH" > "$SANDBOX/bin/go"
printf '#!/usr/bin/env bash\n[ -n "${MOCK_LINT_SLEEP:-}" ] && sleep "$MOCK_LINT_SLEEP"\necho "lint-done" >> "%s"\nexit "${MOCK_LINT_RC:-0}"\n' "$LINT_PAR_LOG" > "$SANDBOX/bin/golangci-lint"
printf '#!/usr/bin/env bash\n[ -n "${MOCK_DC_SLEEP:-}" ] && sleep "$MOCK_DC_SLEEP"\necho "dc-done" >> "%s"\nexit "${MOCK_DC_RC:-0}"\n' "$LINT_PAR_LOG" > "$SANDBOX/scripts/check-deadcode.sh"
printf '#!/usr/bin/env bash\nexit 0\n' > "$SANDBOX/bin/bazel"
chmod +x "$SANDBOX/bin/go" "$SANDBOX/bin/golangci-lint" "$SANDBOX/scripts/check-deadcode.sh" "$SANDBOX/bin/bazel"

run_verify_test() { HOME="$EMPTY_HOME" GOPATH="$EMPTY_GOPATH" PATH="$SANDBOX/bin:$PATH" "$SANDBOX/scripts/verify.sh" "$@"; }

: > "$LINT_PAR_LOG"
! MOCK_LINT_RC=1 MOCK_DC_RC=0 MOCK_DC_SLEEP=0.2 run_verify_test --lint-only --full >/dev/null 2>&1 \
    && grep -q "lint-done" "$LINT_PAR_LOG" && grep -q "dc-done" "$LINT_PAR_LOG" \
    && pass "verify.sh waits for both and fails when golangci-lint fails" || fail "parallel lint failure (golangci-lint) not propagated"

: > "$LINT_PAR_LOG"
! MOCK_LINT_RC=0 MOCK_DC_RC=1 MOCK_LINT_SLEEP=0.2 run_verify_test --lint-only --full >/dev/null 2>&1 \
    && grep -q "lint-done" "$LINT_PAR_LOG" && grep -q "dc-done" "$LINT_PAR_LOG" \
    && pass "verify.sh waits for both and fails when check-deadcode.sh fails" || fail "parallel lint failure (check-deadcode.sh) not propagated"

BUILDIFIER_LOG="$TMPDIR_TEST/buildifier.log"
printf '#!/usr/bin/env bash\necho "$*" >> "%s"\nexit 0\n' "$BUILDIFIER_LOG" > "$SANDBOX/bin/buildifier"
chmod +x "$SANDBOX/bin/buildifier"

echo "docs tweak" >> "$SANDBOX/docs/README.md" && git -C "$SANDBOX" add docs/README.md && git -C "$SANDBOX" commit -q -m "docs tweak"
: > "$BUILDIFIER_LOG"
run_verify_test --lint-only --base HEAD~1 >/dev/null
[ ! -s "$BUILDIFIER_LOG" ] && pass "verify.sh skips buildifier on docs-only diff" || fail "buildifier ran on docs-only diff"

echo "# edit" >> "$SANDBOX/pkg/b/BUILD.bazel" && git -C "$SANDBOX" add pkg/b/BUILD.bazel && git -C "$SANDBOX" commit -q -m "edit b BUILD.bazel"
: > "$BUILDIFIER_LOG"
run_verify_test --lint-only --base HEAD~1 >/dev/null
grep -q "pkg/b/BUILD.bazel" "$BUILDIFIER_LOG" && ! grep -q "pkg/a/BUILD.bazel" "$BUILDIFIER_LOG" \
    && pass "verify.sh scopes buildifier to changed bazel files in diff mode" || fail "buildifier scoping mismatch"
