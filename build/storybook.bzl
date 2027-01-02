"""Shared Storybook static build macro that dereferences symlinks inside tree artifacts."""

load("@aspect_rules_js//js:defs.bzl", "js_binary", "js_run_binary")
load("@bazel_lib//lib:copy_file.bzl", "copy_file")

def storybook_dist(name, srcs, out_dir = "storybook-static", visibility = None):
    """Builds Storybook and dereferences output symlinks for Blaze/Bazel tree-artifact validity.

    Args:
      name: Name of the resulting storybook directory target.
      srcs: Input files, node_modules, and libraries required by Storybook.
      out_dir: Output directory name passed to `storybook build -o`.
      visibility: Optional Bazel visibility list for the output target.
    """
    script_name = name + "_build_script"
    tool_name = name + "_bin"
    copy_file(
        name = script_name,
        src = Label("//build:build-storybook.mjs"),
        out = name + "_build_storybook.mjs",
    )
    js_binary(
        name = tool_name,
        chdir = native.package_name(),
        data = srcs,
        entry_point = ":" + script_name,
    )
    js_run_binary(
        name = name,
        srcs = srcs,
        args = [out_dir],
        chdir = native.package_name(),
        mnemonic = "Storybook",
        out_dirs = [out_dir],
        tool = ":" + tool_name,
        visibility = visibility,
    )
