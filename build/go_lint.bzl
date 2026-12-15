"""Bazel test rules for cached per-package golangci-lint and serialized whole-repo deadcode."""

GoSrcsInfo = provider(
    doc = "Transitive repository-local Go source and embed files for a target.",
    fields = {
        "srcs": "depset of repo-local source and embed files.",
    },
)

def _shell_quote(s):
    return "'" + s.replace("'", "'\\''") + "'"

def _go_srcs_aspect_impl(target, ctx):
    if target.label.repo_name != "":
        return [GoSrcsInfo(srcs = depset())]

    direct = []
    if hasattr(ctx.rule.files, "srcs"):
        direct.extend(ctx.rule.files.srcs)
    if hasattr(ctx.rule.files, "embedsrcs"):
        direct.extend(ctx.rule.files.embedsrcs)

    transitive = []
    for attr_name in ("deps", "embed"):
        if hasattr(ctx.rule.attr, attr_name):
            val = getattr(ctx.rule.attr, attr_name)
            deps = val if type(val) == "list" else ([val] if val != None else [])
            for dep in deps:
                if GoSrcsInfo in dep:
                    transitive.append(dep[GoSrcsInfo].srcs)

    return [GoSrcsInfo(srcs = depset(direct = direct, transitive = transitive))]

_go_srcs_aspect = aspect(
    implementation = _go_srcs_aspect_impl,
    attr_aspects = ["deps", "embed"],
)

def _cache_setup_lines():
    return [
        'REAL_HOME=$(getent passwd "$(id -u)" 2>/dev/null | cut -d: -f6 || true)',
        "if [ -d /data/cache/go/pkg/mod ] || { [ -d /data/cache ] && [ -w /data/cache ]; }; then",
        "  export GOMODCACHE=/data/cache/go/pkg/mod",
        "  export GOCACHE=/data/cache/go-build",
        "  export GOLANGCI_LINT_CACHE=/data/cache/golangci-lint",
        '  mkdir -p "$GOMODCACHE" "$GOCACHE" "$GOLANGCI_LINT_CACHE" 2>/dev/null || true',
        'elif [ -n "${REAL_HOME}" ] && [ -d "${REAL_HOME}" ] && [ -w "${REAL_HOME}" ]; then',
        '  export GOMODCACHE="${REAL_HOME}/go/pkg/mod"',
        '  export GOCACHE="${REAL_HOME}/.cache/go-build"',
        '  export GOLANGCI_LINT_CACHE="${REAL_HOME}/.cache/golangci-lint"',
        '  mkdir -p "$GOMODCACHE" "$GOCACHE" "$GOLANGCI_LINT_CACHE"',
        "else",
        '  export GOMODCACHE="${TEST_TMPDIR}/gomodcache"',
        '  export GOCACHE="${TEST_TMPDIR}/gocache"',
        '  export GOLANGCI_LINT_CACHE="${TEST_TMPDIR}/golangci-lint-cache"',
        "fi",
        'case " ${GOFLAGS:-} " in',
        '  *" -trimpath "*) export GOFLAGS ;;',
        '  *) export GOFLAGS="${GOFLAGS:+${GOFLAGS} }-trimpath" ;;',
        "esac",
    ]

def _merge_tags(tags, required):
    merged = list(tags)
    for tag in required:
        if tag not in merged:
            merged.append(tag)
    return merged

def _go_lint_test_impl(ctx):
    runner = ctx.actions.declare_file(ctx.label.name + "_runner.sh")

    lines = [
        "#!/bin/sh",
        "set -eu",
        'SRC="${TEST_TMPDIR}/src"',
        'rm -rf "${SRC}"',
        'cp -rL "${TEST_SRCDIR}/${TEST_WORKSPACE:-_main}" "${SRC}"',
        'cd "${SRC}"',
    ] + _cache_setup_lines() + [
        "exec env GOTOOLCHAIN=" + _shell_quote(ctx.attr.gotoolchain) +
        " golangci-lint run --concurrency " + str(ctx.attr.concurrency) +
        " --allow-parallel-runners --config .golangci.yml " + _shell_quote(ctx.attr.pkg),
    ]

    ctx.actions.write(
        output = runner,
        content = "\n".join(lines) + "\n",
        is_executable = True,
    )

    transitive_srcs = [
        t[GoSrcsInfo].srcs
        for t in ctx.attr.targets
        if GoSrcsInfo in t
    ]
    runfiles = ctx.runfiles(
        files = [ctx.file._go_mod, ctx.file._go_sum, ctx.file._golangci_yml, ctx.file._tool_versions],
        transitive_files = depset(transitive = transitive_srcs),
    )
    return [DefaultInfo(executable = runner, runfiles = runfiles)]

_go_lint_test = rule(
    implementation = _go_lint_test_impl,
    test = True,
    attrs = {
        "concurrency": attr.int(default = 2),
        "gotoolchain": attr.string(default = "auto"),
        "pkg": attr.string(mandatory = True),
        "targets": attr.label_list(
            mandatory = True,
            aspects = [_go_srcs_aspect],
        ),
        "_go_mod": attr.label(
            default = Label("//:go.mod"),
            allow_single_file = True,
        ),
        "_go_sum": attr.label(
            default = Label("//:go.sum"),
            allow_single_file = True,
        ),
        "_golangci_yml": attr.label(
            default = Label("//:.golangci.yml"),
            allow_single_file = True,
        ),
        "_tool_versions": attr.label(
            default = Label("@go_lint_tools//:tool_versions.txt"),
            allow_single_file = True,
        ),
    },
)

def go_lint_test(name, targets, pkg, concurrency = 2, gotoolchain = "auto", tags = []):
    """Defines a cached Bazel test running golangci-lint on a single Go package.

    Args:
        name: Name of the test target.
        targets: Go targets whose transitive repo-local sources are linted.
        pkg: Go package pattern relative to the module root (e.g. "./pkg/foo").
        concurrency: Max internal golangci-lint workers for this target.
        gotoolchain: Go toolchain version passed via GOTOOLCHAIN.
        tags: Additional Bazel tags.
    """
    _go_lint_test(
        name = name,
        targets = targets,
        pkg = pkg,
        concurrency = concurrency,
        gotoolchain = gotoolchain,
        tags = _merge_tags(tags, ["no-sandbox", "go-lint", "resources:memory:2048"]),
    )

def _go_deadcode_test_impl(ctx):
    runner = ctx.actions.declare_file(ctx.label.name + "_runner.sh")

    lines = [
        "#!/bin/sh",
        "set -eu",
        'SRC="${TEST_TMPDIR}/src"',
        'rm -rf "${SRC}"',
        'cp -rL "${TEST_SRCDIR}/${TEST_WORKSPACE:-_main}" "${SRC}"',
        'cd "${SRC}"',
    ] + _cache_setup_lines() + [
        "run_deadcode() {",
        '  dc=$(deadcode -test -filter="^github\\.com/azylman/aerial/" ./...)',
        '  if [ -n "$dc" ]; then',
        '    printf "Unreachable code detected:\\n%s\\n" "$dc" >&2',
        "    return 1",
        "  fi",
        "}",
        "if command -v flock >/dev/null 2>&1; then",
        "  exec 9>/tmp/aerial-deadcode.lock",
        "  flock 9",
        "  run_deadcode",
        "else",
        "  run_deadcode",
        "fi",
    ]

    ctx.actions.write(
        output = runner,
        content = "\n".join(lines) + "\n",
        is_executable = True,
    )

    transitive_srcs = [
        t[GoSrcsInfo].srcs
        for t in ctx.attr.targets
        if GoSrcsInfo in t
    ]
    runfiles = ctx.runfiles(
        files = [ctx.file._go_mod, ctx.file._go_sum, ctx.file._tool_versions],
        transitive_files = depset(transitive = transitive_srcs),
    )
    return [DefaultInfo(executable = runner, runfiles = runfiles)]

_go_deadcode_test = rule(
    implementation = _go_deadcode_test_impl,
    test = True,
    attrs = {
        "targets": attr.label_list(
            mandatory = True,
            aspects = [_go_srcs_aspect],
        ),
        "_go_mod": attr.label(
            default = Label("//:go.mod"),
            allow_single_file = True,
        ),
        "_go_sum": attr.label(
            default = Label("//:go.sum"),
            allow_single_file = True,
        ),
        "_tool_versions": attr.label(
            default = Label("@go_lint_tools//:tool_versions.txt"),
            allow_single_file = True,
        ),
    },
)

def go_deadcode_test(name, targets, tags = []):
    """Defines a cached, flock-serialized Bazel test running whole-repo deadcode.

    Args:
        name: Name of the test target.
        targets: All repo Go targets whose transitive sources feed deadcode.
        tags: Additional Bazel tags.
    """
    _go_deadcode_test(
        name = name,
        targets = targets,
        size = "large",
        tags = _merge_tags(tags, ["no-sandbox", "go-lint", "go-deadcode", "resources:memory:5120"]),
    )
