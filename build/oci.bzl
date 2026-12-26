"""Rules and macros for building and transitioning Aerial OCI container images."""

load("@rules_oci//oci:defs.bzl", "oci_image", "oci_image_index", "oci_load", "oci_push")
load("@rules_pkg//pkg:tar.bzl", "pkg_tar")

MULTIARCH_PLATFORMS = [
    "@rules_go//go/toolchain:linux_amd64",
    "@rules_go//go/toolchain:linux_arm64",
]

def _go_prod_cover_transition_impl(_settings, _attr):
    return {
        "//command_line_option:collect_code_coverage": True,
        "//command_line_option:instrumentation_filter": "^//(pkg|services|mcp|images)[/:]",
        "//command_line_option:strip": "always",
        "@rules_go//go/config:cover_format": "go_cover",
        "@rules_go//go/config:pure": True,
        "@rules_go//go/config:tags": ["timetzdata"],
    }

_go_prod_cover_transition = transition(
    implementation = _go_prod_cover_transition_impl,
    inputs = [],
    outputs = [
        "//command_line_option:collect_code_coverage",
        "//command_line_option:instrumentation_filter",
        "//command_line_option:strip",
        "@rules_go//go/config:cover_format",
        "@rules_go//go/config:pure",
        "@rules_go//go/config:tags",
    ],
)

def _go_cover_binary_impl(ctx):
    actual = ctx.attr.actual[0]
    orig_exe = actual[DefaultInfo].files.to_list()[0]
    out_exe = ctx.actions.declare_file(ctx.label.name)
    ctx.actions.symlink(
        output = out_exe,
        target_file = orig_exe,
        is_executable = True,
    )
    return [
        DefaultInfo(
            files = depset([out_exe]),
            runfiles = actual[DefaultInfo].default_runfiles,
            executable = out_exe,
        ),
    ]

go_cover_binary = rule(
    implementation = _go_cover_binary_impl,
    attrs = {
        "actual": attr.label(
            cfg = _go_prod_cover_transition,
            mandatory = True,
        ),
    },
    executable = True,
)

def _go_pure_binary_transition_impl(_settings, _attr):
    return {
        "//command_line_option:strip": "always",
        "@rules_go//go/config:pure": True,
        "@rules_go//go/config:tags": ["timetzdata"],
    }

_go_pure_binary_transition = transition(
    implementation = _go_pure_binary_transition_impl,
    inputs = [],
    outputs = [
        "//command_line_option:strip",
        "@rules_go//go/config:pure",
        "@rules_go//go/config:tags",
    ],
)

def _go_pure_binary_impl(ctx):
    actual = ctx.attr.actual[0]
    return [
        DefaultInfo(
            files = actual[DefaultInfo].files,
            runfiles = actual[DefaultInfo].default_runfiles,
        ),
    ]

go_pure_binary = rule(
    implementation = _go_pure_binary_impl,
    attrs = {
        "actual": attr.label(
            cfg = _go_pure_binary_transition,
            mandatory = True,
        ),
    },
)

def _build_covdata_impl(ctx):
    go = ctx.toolchains["@rules_go//go:toolchain"]
    out = ctx.actions.declare_file("covdata")
    goroot = go.sdk.root_file.dirname
    goarch = "arm64" if ctx.target_platform_has_constraint(
        ctx.attr._arm64_constraint[platform_common.ConstraintValueInfo],
    ) else "amd64"
    ctx.actions.run_shell(
        outputs = [out],
        inputs = depset([go.sdk.go, go.sdk.package_list, go.sdk.root_file], transitive = [go.sdk.srcs, go.sdk.tools, go.sdk.libs, go.sdk.headers]),
        command = """
            set -e
            export GOROOT="$PWD/{goroot}"
            export GOCACHE="$PWD/.gocache"
            export CGO_ENABLED=0
            export GOOS=linux
            export GOARCH={goarch}
            "{go_bin}" build -trimpath -ldflags='-s -w' -o "{out}" cmd/covdata
        """.format(
            goroot = goroot,
            goarch = goarch,
            go_bin = go.sdk.go.path,
            out = out.path,
        ),
        mnemonic = "BuildCovdata",
    )
    return [DefaultInfo(files = depset([out]))]

build_covdata = rule(
    implementation = _build_covdata_impl,
    attrs = {
        "_arm64_constraint": attr.label(default = "@platforms//cpu:arm64"),
    },
    toolchains = ["@rules_go//go:toolchain"],
)

def _exec_files_impl(ctx):
    return [DefaultInfo(files = depset(transitive = [src[DefaultInfo].files for src in ctx.attr.srcs]))]

exec_files = rule(
    implementation = _exec_files_impl,
    attrs = {
        "srcs": attr.label_list(
            allow_files = True,
            cfg = "exec",
        ),
    },
)

def oci_extract_file(
        name,
        image,
        path,
        out = None,
        executable = False,
        visibility = None):
    """Extracts a single file from an oci.pull image layout's layer blobs.

    Args:
        name: Target name for the genrule.
        image: Label or select() resolving to a single-platform oci.pull repo target.
        path: File path inside the container image (leading slash optional).
        out: Output filename (defaults to name).
        executable: Whether to mark the extracted file executable.
        visibility: Optional Bazel visibility list.
    """
    out_file = out or name
    rel_path = path.lstrip("/")
    escaped_path = rel_path.replace(".", r"\.")
    chmod_cmd = 'chmod 0755 "$@" && ' if executable else ""

    native.genrule(
        name = name,
        srcs = [image] if type(image) == "string" else image,
        outs = [out_file],
        executable = executable,
        visibility = visibility,
        cmd = r"""
            set -euo pipefail
            found=0
            for blob in $(SRCS)/blobs/sha256/*; do
                entry=$$(tar -tf "$$blob" 2>/dev/null | grep -E '^(\./)?{escaped_path}$$' | head -n1 || true)
                if [ -n "$$entry" ]; then
                    tar -xOf "$$blob" "$$entry" > "$@"
                    {chmod_cmd}found=1
                    break
                fi
            done
            if [ "$$found" -ne 1 ] || [ ! -s "$@" ]; then
                echo "{rel_path} not found in $(SRCS)" >&2
                exit 1
            fi
        """.format(
            escaped_path = escaped_path,
            chmod_cmd = chmod_cmd,
            rel_path = rel_path,
        ),
    )

def aerial_oci_image(
        name,
        image_prefix = "aerial",
        multiarch = True,
        **kwargs):
    """Builds an OCI container image (and multi-arch index by default) with load/push targets.

    Args:
        name: Top-level publishable target name.
        image_prefix: Image repository prefix.
        multiarch: When True, wraps <name>_image in a linux/amd64 + linux/arm64 oci_image_index.
        **kwargs: Arguments passed to oci_image.
    """
    image_name = name + "_image" if multiarch else name
    oci_image(
        name = image_name,
        **kwargs,
    )

    if multiarch:
        oci_image_index(
            name = name,
            images = [":" + image_name],
            platforms = MULTIARCH_PLATFORMS,
        )

    oci_load(
        name = "load_" + name,
        image = ":" + image_name,
        repo_tags = ["ghcr.io/azylman/" + image_prefix + "-" + name + ":local"],
    )

    oci_push(
        name = "push_" + name,
        image = ":" + name,
        repository = "ghcr.io/azylman/" + image_prefix + "-" + name,
    )

def aerial_go_image(
        name,
        binary = None,
        bin_path = None,
        workdir = "/app",
        base = "@distroless_static",
        user = "65532:65532",
        cover = True,
        extra_tars = [],
        entrypoint = None,
        cmd = None,
        env = None,
        exposed_ports = ["8080/tcp"],
        image_prefix = "aerial",
        multiarch = True,
        **kwargs):
    """Builds an OCI container image for an Aerial Go service binary.

    Args:
        name: Target image name.
        binary: Build target of the binary to package.
        bin_path: Absolute destination path inside the container.
        workdir: Working directory inside the container.
        base: Base OCI image reference.
        user: UID:GID pair for container user.
        cover: Whether to build with coverage instrumentation.
        extra_tars: Additional tar layer targets.
        entrypoint: Container entrypoint list.
        cmd: Container default command list.
        env: Environment variables map.
        exposed_ports: List of exposed network ports.
        image_prefix: Image repository prefix.
        multiarch: When True, builds a linux/amd64 + linux/arm64 oci_image_index.
        **kwargs: Additional arguments passed to oci_image.
    """
    if binary == None:
        if name in ["docket-mcp", "kernel-mcp"]:
            binary = "//mcp/" + name + ":" + name
        else:
            binary = "//services/" + name + ":" + name

    if bin_path == None:
        bin_path = "/app/" + name

    if cover:
        cover_bin_name = name + "_cover_bin"
        go_cover_binary(
            name = cover_bin_name,
            actual = binary,
        )
        bin_target = ":" + cover_bin_name
    else:
        pure_bin_name = name + "_pure_bin"
        go_pure_binary(
            name = pure_bin_name,
            actual = binary,
        )
        bin_target = ":" + pure_bin_name

    layer_target = name + "_bin_tar"
    pkg_tar(
        name = layer_target,
        files = {bin_target: bin_path.lstrip("/")},
        mode = "0755",
    )
    native.alias(
        name = name + "_layer",
        actual = ":" + layer_target,
    )

    tars = [":" + layer_target] + extra_tars

    if entrypoint == None:
        entrypoint = [bin_path]

    # Distroless rules_oci images omit shells/curl/wget and Docker-level HEALTHCHECK directives;
    # Kubernetes livenessProbe and readinessProbe HTTP checks in k8s/*.yaml supervise service health.
    aerial_oci_image(
        name = name,
        base = base,
        tars = tars,
        entrypoint = entrypoint,
        cmd = cmd,
        env = env,
        exposed_ports = exposed_ports,
        user = user,
        workdir = workdir,
        image_prefix = image_prefix,
        multiarch = multiarch,
        **kwargs,
    )
