# Sourced by scripts/test-verify.sh: hermetic tests for go.mod / MODULE.bazel scoping and gazelle skipping.

GM_SANDBOX="$TMPDIR_TEST/gm-repo"
mkdir -p "$GM_SANDBOX/scripts/lib" "$GM_SANDBOX/pkg/a" "$GM_SANDBOX/k8s" "$GM_SANDBOX/bin"
cp "$REPO_ROOT/scripts/verify.sh" "$GM_SANDBOX/scripts/verify.sh"; cp "$REPO_ROOT/scripts/lib/gomod-scope.sh" "$GM_SANDBOX/scripts/lib/gomod-scope.sh"; chmod +x "$GM_SANDBOX/scripts/verify.sh"
GM_ENSURE_LOG="$TMPDIR_TEST/gm-ensure.log"; GM_BAZEL_LOG="$TMPDIR_TEST/gm-bazel.log"
printf 'ensure_bazel_build_files() { echo "called" >> "%s"; }\n' "$GM_ENSURE_LOG" > "$GM_SANDBOX/scripts/lib/hermetic-go-env.sh"
printf '#!/usr/bin/env bash\necho "$*" >> "%s"\nexit 0\n' "$GM_BAZEL_LOG" > "$GM_SANDBOX/bin/bazel"
printf '#!/usr/bin/env bash\n[ "${1:-}" = "env" ] && echo "%s"\nexit 0\n' "$EMPTY_GOPATH" > "$GM_SANDBOX/bin/go"
chmod +x "$GM_SANDBOX/bin/bazel" "$GM_SANDBOX/bin/go"
git -C "$GM_SANDBOX" init -q; git -C "$GM_SANDBOX" config user.email "test@example.com"; git -C "$GM_SANDBOX" config user.name "Test"
cat > "$GM_SANDBOX/go.mod" <<'EOF'
module github.com/azylman/aerial

go 1.26.0

require (
	github.com/foo/bar v1.0.0
)
EOF
echo "github.com/foo/bar v1.0.0 h1:abc=" > "$GM_SANDBOX/go.sum"
cat > "$GM_SANDBOX/MODULE.bazel" <<'EOF'
bazel_dep(name = "rules_go", version = "0.65.0")
go_deps = use_extension("@gazelle//:extensions.bzl", "go_deps")
use_repo(go_deps, "com_github_foo_bar")
EOF
touch "$GM_SANDBOX/pkg/a/BUILD.bazel" "$GM_SANDBOX/k8s/BUILD.bazel"
git -C "$GM_SANDBOX" add . && git -C "$GM_SANDBOX" commit -q -m "base" && git -C "$GM_SANDBOX" branch -M main

run_gm_verify() { HOME="$EMPTY_HOME" GOPATH="$EMPTY_GOPATH" PATH="$GM_SANDBOX/bin:$PATH" "$GM_SANDBOX/scripts/verify.sh" "$@"; }

# 5a. Purely additive go.mod + go.sum + use_repo(go_deps, ...) stays in scoped rdeps mode
cat > "$GM_SANDBOX/go.mod" <<'EOF'
module github.com/azylman/aerial

go 1.26.0

require (
	github.com/foo/bar v1.0.0
	github.com/foo/baz v0.1.0
)
EOF
echo "github.com/foo/baz v0.1.0 h1:def=" >> "$GM_SANDBOX/go.sum"
sed -i 's/"com_github_foo_bar"/"com_github_foo_bar", "com_github_foo_baz"/' "$GM_SANDBOX/MODULE.bazel"
git -C "$GM_SANDBOX" add go.mod go.sum MODULE.bazel && git -C "$GM_SANDBOX" commit -q -m "additive dep"
: > "$GM_BAZEL_LOG"; : > "$GM_ENSURE_LOG"
run_gm_verify --tests-only --base HEAD~1 >/dev/null
[ -s "$GM_ENSURE_LOG" ] && ! grep -q "kind('go_test rule', //...)" "$GM_BAZEL_LOG" \
    && pass "verify.sh additive go.mod + use_repo(go_deps) stays in scoped mode" \
    || fail "additive go.mod wrongly triggered full mode: $(cat "$GM_BAZEL_LOG")"

# 5b. Bumped go.mod dependency resolves to @<repo>//... in bazel query rdeps(...)
sed -i 's|github.com/foo/bar v1.0.0|github.com/foo/bar v1.1.0|' "$GM_SANDBOX/go.mod"
git -C "$GM_SANDBOX" add go.mod && git -C "$GM_SANDBOX" commit -q -m "bump foo/bar"
: > "$GM_BAZEL_LOG"
run_gm_verify --tests-only --base HEAD~1 >/dev/null
grep -q "rdeps(//..., set(@com_github_foo_bar//..." "$GM_BAZEL_LOG" && ! grep -q "kind('go_test rule', //...)" "$GM_BAZEL_LOG" \
    && pass "verify.sh bumped go.mod dep queries rdeps for @com_github_foo_bar//..." \
    || fail "bumped dep did not query @com_github_foo_bar//...: $(cat "$GM_BAZEL_LOG")"

# 5c. go.mod go-version change fails closed to full mode
sed -i 's|^go 1.26.0|go 1.27.0|' "$GM_SANDBOX/go.mod"
git -C "$GM_SANDBOX" add go.mod && git -C "$GM_SANDBOX" commit -q -m "bump go version"
: > "$GM_BAZEL_LOG"
run_gm_verify --tests-only --base HEAD~1 >/dev/null
grep -q "kind('go_test rule', //...)" "$GM_BAZEL_LOG" \
    && pass "verify.sh go.mod go-version change fails closed to full mode" \
    || fail "go.mod go-version change should fail closed to full mode"

# 5d. Edit inside an existing multi-line replace block fails closed to full mode
printf '\nreplace (\n\tgithub.com/foo/bar => ../bar\n)\n' >> "$GM_SANDBOX/go.mod"
git -C "$GM_SANDBOX" add go.mod && git -C "$GM_SANDBOX" commit -q -m "add replace block"
sed -i 's|github.com/foo/bar => ../bar|github.com/foo/bar => ../bar\n\tgithub.com/x/y v1.0.0 => ../y|' "$GM_SANDBOX/go.mod"
git -C "$GM_SANDBOX" add go.mod && git -C "$GM_SANDBOX" commit -q -m "edit inside replace block"
: > "$GM_BAZEL_LOG"
run_gm_verify --tests-only --base HEAD~1 >/dev/null
grep -q "kind('go_test rule', //...)" "$GM_BAZEL_LOG" \
    && pass "verify.sh edit inside replace block fails closed to full mode" \
    || fail "edit inside replace block should fail closed to full mode"

# 5e. Non-go_deps MODULE.bazel edit (bazel_dep) fails closed to full mode
sed -i 's|version = "0.65.0"|version = "0.66.0"|' "$GM_SANDBOX/MODULE.bazel"
git -C "$GM_SANDBOX" add MODULE.bazel && git -C "$GM_SANDBOX" commit -q -m "bump rules_go"
: > "$GM_BAZEL_LOG"
run_gm_verify --tests-only --base HEAD~1 >/dev/null
grep -q "kind('go_test rule', //...)" "$GM_BAZEL_LOG" \
    && pass "verify.sh non-go_deps MODULE.bazel edit fails closed to full mode" \
    || fail "MODULE.bazel bazel_dep edit should fail closed to full mode"

# 5f. k8s/*.yaml-only diff calls ensure_bazel_build_files before bazel query
echo "kind: ConfigMap" > "$GM_SANDBOX/k8s/test.yaml"
git -C "$GM_SANDBOX" add k8s/test.yaml && git -C "$GM_SANDBOX" commit -q -m "k8s manifest"
: > "$GM_BAZEL_LOG"; : > "$GM_ENSURE_LOG"
run_gm_verify --tests-only --base HEAD~1 >/dev/null
[ -s "$GM_ENSURE_LOG" ] && grep -q "//k8s:all" "$GM_BAZEL_LOG" \
    && pass "verify.sh k8s-only diff runs gazelle before bazel query" \
    || fail "k8s-only diff missed gazelle or //k8s:all query"
