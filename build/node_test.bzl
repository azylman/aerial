"""Hermetic Node.js syntax check and node:test runner rule."""

def _shell_quote(s):
    return "'" + s.replace("'", "'\\''") + "'"

def _node_test_impl(ctx):
    node_bin = ctx.executable._node_bin
    runner = ctx.actions.declare_file(ctx.label.name + "_runner.sh")

    lines = [
        "#!/bin/sh",
        "set -eu",
        'ROOT="${TEST_SRCDIR}/${TEST_WORKSPACE:-_main}"',
        'NODE="${ROOT}/' + node_bin.short_path + '"',
        'cd "${ROOT}"',
    ]

    if ctx.attr.chdir:
        lines.append("cd " + _shell_quote(ctx.attr.chdir))

    for check in ctx.attr.checks:
        lines.append('"$NODE" --check ' + _shell_quote(check))

    if ctx.attr.tests:
        test_args = " ".join([_shell_quote(t) for t in ctx.attr.tests])
        lines.append('"$NODE" --test ' + test_args)

    ctx.actions.write(
        output = runner,
        content = "\n".join(lines) + "\n",
        is_executable = True,
    )

    runfiles = ctx.runfiles(
        files = ctx.files.data + ctx.files._node_files + [node_bin],
    )
    runfiles = runfiles.merge_all([
        target[DefaultInfo].default_runfiles
        for target in ctx.attr.data
    ])
    return [DefaultInfo(executable = runner, runfiles = runfiles)]

_node_test = rule(
    implementation = _node_test_impl,
    test = True,
    attrs = {
        "checks": attr.string_list(default = []),
        "tests": attr.string_list(default = []),
        "data": attr.label_list(allow_files = True, default = []),
        "chdir": attr.string(default = ""),
        "_node_bin": attr.label(
            default = Label("@nodejs_linux_amd64//:node_bin"),
            allow_single_file = True,
            executable = True,
            cfg = "exec",
        ),
        "_node_files": attr.label(
            default = Label("@nodejs_linux_amd64//:node_files"),
            allow_files = True,
        ),
    },
)

def node_test(name, checks = [], tests = [], data = [], chdir = "", tags = []):
    _node_test(
        name = name,
        checks = checks,
        tests = tests,
        data = data,
        chdir = chdir,
        tags = tags,
    )
