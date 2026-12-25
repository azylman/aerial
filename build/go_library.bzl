"""Macro wrapping rules_go go_library to emit per-package lint targets when no go_test exists."""

load("@rules_go//go:def.bzl", _go_library = "go_library")
load("//build:go_lint.bzl", "go_lint_test")

def go_library(name, **kwargs):
    """Defines a Go library target and a go_lint_test when the package has no *_test.go files.

    Args:
        name: Name of the library target.
        **kwargs: Additional arguments forwarded to rules_go go_library.
    """
    vis = [v for v in kwargs.get("visibility", []) if v != "//visibility:private"]
    if "//visibility:public" not in vis and "//:__pkg__" not in vis:
        vis.append("//:__pkg__")
    kwargs["visibility"] = vis

    _go_library(
        name = name,
        **kwargs,
    )

    if not native.glob(["*_test.go"], allow_empty = True):
        pkg = native.package_name()
        lint_pkg = "./" + pkg if pkg else "."
        go_lint_test(
            name = name + "_lint",
            targets = [":" + name],
            pkg = lint_pkg,
        )
