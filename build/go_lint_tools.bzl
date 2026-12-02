"""Repository rule capturing normalized Go lint/deadcode tool versions for Bazel cache keys."""

def _go_lint_tools_repo_impl(rctx):
    res = rctx.execute([
        "sh",
        "-c",
        """
        go_ver=$(go version 2>/dev/null || echo "go:unknown")
        gl_ver=$(golangci-lint version --short 2>/dev/null || golangci-lint --version 2>/dev/null | head -n1 || echo "golangci-lint:unknown")
        dc_bin=$(command -v deadcode 2>/dev/null || true)
        if [ -n "$dc_bin" ]; then
            dc_ver=$(go version -m "$dc_bin" 2>/dev/null | awk '/^\tmod\t/{print $2 " " $3; exit}')
            [ -n "$dc_ver" ] || dc_ver="deadcode:unknown"
        else
            dc_ver="deadcode:missing"
        fi
        printf 'go=%s\ngolangci-lint=%s\ndeadcode=%s\n' "$go_ver" "$gl_ver" "$dc_ver"
        """,
    ])
    content = res.stdout if res.return_code == 0 else "go=unknown\ngolangci-lint=unknown\ndeadcode=unknown\n"
    rctx.file("tool_versions.txt", content, executable = False)
    rctx.file(
        "BUILD.bazel",
        'exports_files(["tool_versions.txt"], visibility = ["//visibility:public"])\n',
        executable = False,
    )

go_lint_tools_repo = repository_rule(
    implementation = _go_lint_tools_repo_impl,
    local = True,
    environ = ["PATH"],
    doc = "Records normalized versions of go, golangci-lint, and deadcode so tool upgrades invalidate Bazel test caches.",
)
