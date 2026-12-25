"""Macro wrapping rules_go go_test to inject standard Aerial testdata fixtures."""

load("@rules_go//go:def.bzl", _go_test = "go_test")
load("//build:go_lint.bzl", "go_lint_test")

def go_test(name, data = [], **kwargs):
    """Defines a Go test target with standard repository fixtures and testdata.

    Args:
        name: Name of the test target.
        data: Additional runtime data files or targets.
        **kwargs: Additional arguments forwarded to rules_go go_test.
    """
    pkg = native.package_name()
    extra_data = []

    # Root testdata (prlifecycle fixtures)
    if (
        pkg == "pkg/prwire" or
        pkg.startswith("services/vanadis-restate/internal/prstate") or
        pkg == "services/synapse/internal/router"
    ):
        extra_data.append("//:testdata")

    # Canonical hooks fixture for eri env tests
    if pkg == "services/eri/pkg/env":
        extra_data.append("//:canonical_hooks")

    # Console static assets for console server tests
    if pkg.startswith("services/console"):
        extra_data.append("//services/console/static:static")

    # Synapse testdata for synapse internal subpackages
    if pkg.startswith("services/synapse") and pkg != "services/synapse":
        extra_data.append("//services/synapse/testdata:testdata")

    restate_data = []
    restate_env = None

    # Restate server binary for integration tests
    if pkg in ("services/eri/pkg/restatetest", "services/eri/pkg/queue"):
        restate_data = select({
            "@rules_go//go/platform:linux_arm64": ["@restate_server_linux_arm64//:restate-server"],
            "//conditions:default": ["@restate_server_linux_amd64//:restate-server"],
        })
        restate_env = select({
            "@rules_go//go/platform:linux_arm64": {"RESTATE_SERVER_BIN": "$(rootpath @restate_server_linux_arm64//:restate-server)"},
            "//conditions:default": {"RESTATE_SERVER_BIN": "$(rootpath @restate_server_linux_amd64//:restate-server)"},
        })

    # Schema.sql only for packages running database tests with pgtest
    if (
        pkg.startswith("services/eri") or
        pkg.startswith("services/coven") or
        pkg.startswith("services/haro") or
        pkg.startswith("services/prospera") or
        pkg.startswith("services/transcripts") or
        pkg.startswith("services/vanadis") or
        pkg == "pkg/pgtest" or
        pkg == "pkg/hermetictest" or
        pkg == "pkg/pgutil"
    ):
        extra_data.append("//services/eri/pkg/db:schema.sql")

    all_data = list(data)
    for d in extra_data:
        if d not in all_data:
            all_data.append(d)

    if restate_data:
        all_data = all_data + restate_data

    if restate_env != None and "env" not in kwargs:
        kwargs["env"] = restate_env

    vis = [v for v in kwargs.get("visibility", []) if v != "//visibility:private"]
    if "//visibility:public" not in vis and "//:__pkg__" not in vis:
        vis.append("//:__pkg__")
    kwargs["visibility"] = vis

    _go_test(
        name = name,
        data = all_data,
        **kwargs,
    )

    lint_targets = [":" + name]
    for rule_name, rule_attrs in native.existing_rules().items():
        if rule_attrs.get("kind") == "go_library":
            lint_targets.append(":" + rule_name)

    lint_pkg = "./" + pkg if pkg else "."
    go_lint_test(
        name = name + "_lint",
        targets = lint_targets,
        pkg = lint_pkg,
    )
