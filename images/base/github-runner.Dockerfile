# syntax=docker/dockerfile:1
# Standalone base image for aerial-github-runner (linux/amd64).
# Inherits the shared OS + Go/Node/Bazel/Postgres/Chrome toolchain from aerial-eri-restate-base
# and copies Rust + agent CLIs from the published OCI ImageVolume images so runner-only edits
# do not rebuild eri-restate or unrelated harness images.

ARG IMAGE_OWNER=azylman

FROM ghcr.io/${IMAGE_OWNER}/aerial-eri-restate-base:latest AS eri-restate-base
FROM ghcr.io/${IMAGE_OWNER}/aerial-toolchain-rust:latest AS toolchain-rust
FROM ghcr.io/${IMAGE_OWNER}/aerial-harness-claude:latest AS harness-claude
FROM ghcr.io/${IMAGE_OWNER}/aerial-harness-agy:latest AS harness-agy
FROM ghcr.io/${IMAGE_OWNER}/aerial-harness-muse:latest AS harness-muse

# --- RoboRev builder stage ------------------------------------------------
FROM golang:1.27.5-bookworm AS roborev-builder

ARG ROBOREV_COMMIT=dd816f9c3f87489334c45a165ac569842594f9ba

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    mkdir -p /out/bin && \
    git clone https://github.com/azylman/roborev.git /tmp/roborev && \
    (cd /tmp/roborev && git checkout "${ROBOREV_COMMIT}" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bin/roborev.real ./cmd/roborev) && \
    rm -rf /tmp/roborev

# --- Runner-only CLI tools stage ------------------------------------------
# mise is used strictly at build time and is never shipped in runtime images.
FROM ubuntu:26.04 AS runner-cli-tools

RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    rm -f /etc/apt/apt.conf.d/docker-clean && \
    apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl && \
    mkdir -p /out/usr/local/bin

COPY --link --from=jdxcode/mise:2026.12.20 /usr/local/bin/mise /usr/local/bin/mise
COPY mise.toml /tmp/mise/mise.toml

RUN MISE_DATA_DIR=/opt/mise \
    MISE_CACHE_DIR=/tmp/mise-cache \
    MISE_CONFIG_FILE=/tmp/mise/mise.toml \
    MISE_TRUSTED_CONFIG_PATHS=/tmp/mise \
    mise install --yes github:bazel-contrib/target-determinator && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which target-determinator)" /out/usr/local/bin/target-determinator && \
    /out/usr/local/bin/target-determinator --version && \
    rm -rf /opt/mise /tmp/mise-cache /tmp/mise

# --- GitHub Actions runner target -----------------------------------------
FROM eri-restate-base AS github-runner

# Strip eri-restate-only Bazel throttling/config, SSH include, skills, and hook-guard symlinks
RUN rm -rf \
    /etc/bazel.bazelrc \
    /etc/bazel-downloader.cfg \
    /etc/ssh/ssh_config.d/aerial.conf \
    /opt/skills \
    /opt/superpowers \
    /usr/local/bin/share-guard \
    /usr/local/bin/live-state-guard \
    /usr/local/bin/schedule-guard \
    /usr/local/bin/batch-guard \
    /usr/local/bin/search-guard \
    /usr/local/bin/commit-guard

# Runner-only apt packages
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    apt-get update && apt-get install -y --no-install-recommends \
    libicu78 \
    libkrb5-3 \
    zlib1g \
    libssl3t64 \
    procps \
    python3-venv \
    python3-pip

# Install GitHub CLI (gh)
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    mkdir -p -m 755 /etc/apt/keyrings && \
    curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg -o /etc/apt/keyrings/githubcli-archive-keyring.gpg && \
    chmod go+r /etc/apt/keyrings/githubcli-archive-keyring.gpg && \
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" > /etc/apt/sources.list.d/github-cli.list && \
    apt-get update && apt-get install -y --no-install-recommends gh

# Cut over default bazel entrypoint to blaze (liamwarfield/blaze is intentionally a Bazel 9.3.2 port;
# keep bazelisk/bazel-real intact for fallback and .bazelversion-pinned hosted/arm64 runners via setup-toolchain).
RUN if [ -x /usr/local/bin/blaze ]; then ln -sfn /usr/local/bin/blaze /usr/local/bin/bazel; fi

# Runner-specific toolchain & CLIs: Rust stable + cargo-llvm-cov, roborev, Docker CLI + plugins, claude, agy, muse, target-determinator, actions-runner
COPY --link --from=toolchain-rust /rustup /usr/local/rustup
COPY --link --chown=1000:1000 --from=toolchain-rust /cargo /usr/local/cargo
COPY --link --from=roborev-builder /out/bin/ /usr/local/bin/
COPY --link --from=docker:29-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --link --from=docker:29-cli /usr/local/libexec/docker/cli-plugins/ /usr/local/libexec/docker/cli-plugins/
COPY --link --from=harness-claude / /opt/npm-global
COPY --link --from=harness-agy /bin/ /usr/local/bin/
COPY --link --from=harness-muse /bin/ /usr/local/bin/
COPY --link --from=runner-cli-tools /out/usr/local/bin/ /usr/local/bin/
COPY --link --chown=1000:1000 --from=ghcr.io/actions/actions-runner:2.338.2 /home/runner /actions-runner
RUN /usr/local/bin/target-determinator --version

ENV RUSTUP_HOME="/usr/local/rustup" \
    CARGO_HOME="/usr/local/cargo" \
    PIP_CACHE_DIR=/cache/pip \
    CARGO_TARGET_DIR=/cache/cargo-target \
    NPM_CONFIG_CACHE=/cache/npm \
    PATH="/opt/npm-global/bin:/usr/local/cargo/bin:/usr/local/go/bin:/data/cache/go/bin:/home/ubuntu/go/bin:/root/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

RUN (useradd -m -u 1000 runner 2>/dev/null || true) && \
    mkdir -p /data /home/ubuntu/.roborev /home/ubuntu/.claude/projects /home/ubuntu/.gemini/antigravity-cli /home/ubuntu/.config/muse/sessions /home/ubuntu/.local/share /home/ubuntu/.docker/buildx/instances && \
    chmod 0700 /home/ubuntu/.roborev /home/ubuntu/.claude /home/ubuntu/.gemini /home/ubuntu/.gemini/antigravity-cli /home/ubuntu/.config/muse && \
    printf '{"hasCompletedOnboarding":true}\n' > /home/ubuntu/.claude.json && \
    chmod 0600 /home/ubuntu/.claude.json && \
    printf '{"schema_version":1}\n' > /home/ubuntu/.config/muse/settings.json && \
    chmod 0600 /home/ubuntu/.config/muse/settings.json && \
    ln -sfn /cache /data/cache && \
    ln -sfn /home/ubuntu/.config/muse /home/ubuntu/.local/share/muse && \
    chown -R 1000:1000 /home/ubuntu /data && \
    printf '%s\n' "${PATH}" > /actions-runner/.path && \
    printf '%s\n' \
        "GOCACHE=${GOCACHE}" \
        "GOPATH=${GOPATH}" \
        "GOMODCACHE=${GOMODCACHE}" \
        "GOLANGCI_LINT_CACHE=${GOLANGCI_LINT_CACHE}" \
        "GOFLAGS=${GOFLAGS}" \
        "PIP_CACHE_DIR=${PIP_CACHE_DIR}" \
        "RUSTUP_HOME=${RUSTUP_HOME}" \
        "CARGO_HOME=${CARGO_HOME}" \
        "CARGO_TARGET_DIR=${CARGO_TARGET_DIR}" \
        "NPM_CONFIG_CACHE=${NPM_CONFIG_CACHE}" \
        "BAZELISK_HOME=${BAZELISK_HOME}" \
        > /actions-runner/.env && \
    chown 1000:1000 /actions-runner/.path /actions-runner/.env && \
    chmod 0600 /actions-runner/.path /actions-runner/.env

WORKDIR /actions-runner

ENTRYPOINT ["/entrypoint.sh"]
