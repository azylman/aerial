# syntax=docker/dockerfile:1
# Unified multi-target OS + toolchain base image for aerial-eri-restate and OCI ImageVolume targets.
# Build with `--build-context repo=.` and `images/base` as the primary build context.

# --- Go SDK & Go CLI tools builder stage ----------------------------------
FROM golang:1.27.5-bookworm AS go-tools-builder

# Prune Go SDK test, doc, and api directories before copying to keep /usr/local/go layer static
RUN rm -rf /usr/local/go/test /usr/local/go/doc /usr/local/go/api

WORKDIR /src/tools
COPY tools/go.mod tools/go.sum ./

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    mkdir -p /out/shared/bin && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/shared/bin/deadcode golang.org/x/tools/cmd/deadcode && \
    # bazel-gazelle uses a repo-root go.work + v2/ submodule that the Go module proxy strips; build from its pinned tag.
    GAZELLE_VERSION="$(awk '$1=="github.com/bazelbuild/bazel-gazelle"{print $2}' go.mod)" && \
    git clone --depth 1 --branch "${GAZELLE_VERSION}" https://github.com/bazelbuild/bazel-gazelle.git /tmp/gazelle && \
    (cd /tmp/gazelle && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/shared/bin/gazelle ./cmd/gazelle) && \
    rm -rf /tmp/gazelle

# --- Superpowers stage (eri-restate only) ---------------------------------
FROM alpine:3.25 AS superpowers

ARG SUPERPOWERS_VERSION=v7.0.2
ARG SUPERPOWERS_SHA256=a0bd5d862537ae2caa9a7b5546b7e597eeabda1b9ca8aa67abbbc967c9f2005e

RUN mkdir -p /tmp/superpowers /opt/skills /opt/superpowers && \
    wget -qO /tmp/superpowers.tar.gz "https://github.com/obra/superpowers/archive/refs/tags/${SUPERPOWERS_VERSION}.tar.gz" && \
    echo "${SUPERPOWERS_SHA256}  /tmp/superpowers.tar.gz" | sha256sum -c - && \
    tar -xz --strip-components=1 -C /tmp/superpowers -f /tmp/superpowers.tar.gz && \
    rm -f /tmp/superpowers.tar.gz && \
    for skill in \
        systematic-debugging \
        test-driven-development \
        verification-before-completion \
        brainstorming \
        writing-plans \
        dispatching-parallel-agents \
        receiving-code-review \
        writing-skills; do \
        cp -a "/tmp/superpowers/skills/$skill" /opt/skills/; \
    done && \
    rm -rf /tmp/superpowers && \
    ln -s /opt/skills /opt/superpowers/skills

# --- Rust toolchain builder stage -----------------------------------------
FROM ubuntu:26.04 AS rust-builder

RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    rm -f /etc/apt/apt.conf.d/docker-clean && \
    apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl

ENV RUSTUP_HOME=/usr/local/rustup \
    CARGO_HOME=/usr/local/cargo \
    PATH=/usr/local/cargo/bin:${PATH}

RUN curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh -s -- -y \
    --default-toolchain stable \
    --profile minimal \
    --component rustfmt,clippy,llvm-tools-preview && \
    find /usr/local/rustup/toolchains/*/lib/rustlib/*/bin -mindepth 1 -maxdepth 1 \
        ! -name 'llvm-cov' ! -name 'llvm-profdata' ! -name 'rust-lld' ! -name 'gcc-ld' \
        -exec rm -rf {} + && \
    for bin_dir in /usr/local/rustup/toolchains/*/lib/rustlib/*/bin; do \
        "${bin_dir}/llvm-cov" --version && \
        "${bin_dir}/llvm-profdata" --version; \
    done && \
    rm -rf /usr/local/rustup/toolchains/*/share/doc && \
    chmod -R a+rX /usr/local/rustup /usr/local/cargo

# --- Node / npm global tools stages ---------------------------------------
FROM node:26-bookworm-slim AS npm-claude

ENV NPM_CONFIG_PREFIX=/opt/npm-global

RUN --mount=type=cache,target=/root/.npm \
    npm install -g @anthropic-ai/claude-code

FROM node:26-bookworm-slim AS npm-codex

ENV NPM_CONFIG_PREFIX=/opt/npm-global

RUN --mount=type=cache,target=/root/.npm \
    npm install -g @openai/codex

FROM node:26-bookworm-slim AS npm-aerial-ui-lint

RUN --mount=type=cache,target=/root/.npm \
    npm install --prefix /opt/aerial-ui-lint --no-save @azylman/aerial-ui typescript && \
    /opt/aerial-ui-lint/node_modules/.bin/aerial-ui-lint --help

# --- CLI tools builder stage (mise + non-standard downloads) --------------
# mise is used strictly at build time and is never shipped in runtime images.
FROM ubuntu:26.04 AS cli-tools

ARG TARGETARCH

RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    rm -f /etc/apt/apt.conf.d/docker-clean && \
    apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    tar \
    gzip && \
    mkdir -p /out-shared/usr/local/bin /out-eri/usr/local/bin /out-agy/usr/local/bin /out-muse/usr/local/bin /out-rust/usr/local/bin

COPY --link --from=jdxcode/mise:2026.12.20 /usr/local/bin/mise /usr/local/bin/mise
COPY mise.toml /tmp/mise/mise.toml

RUN MISE_DATA_DIR=/opt/mise \
    MISE_CACHE_DIR=/tmp/mise-cache \
    MISE_CONFIG_FILE=/tmp/mise/mise.toml \
    MISE_TRUSTED_CONFIG_PATHS=/tmp/mise \
    mise install --yes && \
    if [ "${TARGETARCH}" != "amd64" ]; then \
        install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which bazelisk)" /out-shared/usr/local/bin/bazelisk && \
        ln -s bazelisk /out-shared/usr/local/bin/bazel; \
    fi && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which buildifier)" /out-shared/usr/local/bin/buildifier && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which pnpm)" /out-shared/usr/local/bin/pnpm && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which vl-convert)" /out-shared/usr/local/bin/vl-convert && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which d2)" /out-shared/usr/local/bin/d2 && \
    /out-shared/usr/local/bin/pnpm --version && \
    /out-shared/usr/local/bin/vl-convert --version && \
    /out-shared/usr/local/bin/d2 --version && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which helm)" /out-eri/usr/local/bin/helm && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which link-cli)" /out-eri/usr/local/bin/link-cli && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which antigravity)" /out-agy/usr/local/bin/agy && \
    install -m 0755 "$(MISE_DATA_DIR=/opt/mise MISE_CONFIG_FILE=/tmp/mise/mise.toml mise which cargo-llvm-cov)" /out-rust/usr/local/bin/cargo-llvm-cov && \
    /out-rust/usr/local/bin/cargo-llvm-cov llvm-cov --version && \
    rm -rf /opt/mise /tmp/mise-cache /tmp/mise

# Upstream Muse only publishes x86_64 Linux binaries; ship it in linux/arm64 ImageVolumes as well
# so arm64 containerd pulls cleanly and executes transparently via Rosetta 2 binfmt_misc.
ARG MUSE_VERSION=1.4.23-R8977.1
ARG MUSE_SHA256=7ca9e16659f759eab3ae6c4b61c6f1e70f5f3fea1ca961ebd49044a1146956f4
RUN curl -fsSL --retry 5 --retry-all-errors --retry-delay 5 "https://lookaside.facebook.com/lookaside/muse/download/?channel=muse&version=${MUSE_VERSION}&file=muse-x86-linux" -o /out-muse/usr/local/bin/muse && \
    echo "${MUSE_SHA256}  /out-muse/usr/local/bin/muse" | sha256sum -c - && \
    chmod 0755 /out-muse/usr/local/bin/muse

# --- Blaze builder stage (linux/amd64 only; arm64 falls back to bazelisk) -
FROM ubuntu:26.04 AS blaze-builder

ARG TARGETARCH
ARG BLAZE_COMMIT=8d18997abb1ab8b3c05de1ed343484e0853a23e8
ARG BLAZE_ORACLE_BAZEL_VERSION=9.3.2
ARG BLAZE_ORACLE_BAZEL_SHA256=2e14c55c298752d71e8a0bbd762665ffce5966c9ad00ec5d1a8b82a58e7bfa06

WORKDIR /tmp

ENV DEBIAN_FRONTEND=noninteractive \
    GIT_TERMINAL_PROMPT=0 \
    RUSTUP_HOME=/usr/local/rustup \
    CARGO_HOME=/usr/local/cargo \
    RUSTUP_TOOLCHAIN=1.97.0 \
    PATH=/usr/local/cargo/bin:${PATH}

RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    if [ "${TARGETARCH}" = "amd64" ]; then \
        rm -f /etc/apt/apt.conf.d/docker-clean && \
        apt-get update && apt-get install -y --no-install-recommends \
            ca-certificates \
            curl \
            git \
            gcc \
            g++ \
            make \
            pkg-config \
            zlib1g-dev; \
    fi

RUN if [ "${TARGETARCH}" = "amd64" ]; then \
        curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh -s -- -y \
            --default-toolchain 1.97.0 \
            --profile minimal; \
    fi

# crates/blaze/build.rs and crates/blaze_runtime/build.rs require an extracted
# Bazel 9.3.2 install base (install_base_key + A-server.jar) via BLAZE_ORACLE_INSTALL_BASE.
RUN if [ "${TARGETARCH}" = "amd64" ]; then \
        curl -fsSL --retry 5 --retry-all-errors --retry-delay 5 \
            "https://github.com/bazelbuild/bazel/releases/download/${BLAZE_ORACLE_BAZEL_VERSION}/bazel-${BLAZE_ORACLE_BAZEL_VERSION}-linux-x86_64" \
            -o /tmp/bazel-oracle && \
        echo "${BLAZE_ORACLE_BAZEL_SHA256}  /tmp/bazel-oracle" | sha256sum -c - && \
        chmod 0755 /tmp/bazel-oracle && \
        mkdir -p /tmp/blaze-oracle-ws /tmp/blaze-oracle-ur /tmp/blaze-oracle-out && \
        touch /tmp/blaze-oracle-ws/MODULE.bazel && \
        (cd /tmp/blaze-oracle-ws && \
            HOME=/tmp /tmp/bazel-oracle --nosystem_rc --output_user_root=/tmp/blaze-oracle-ur --output_base=/tmp/blaze-oracle-out info release) && \
        (cd /tmp/blaze-oracle-ws && \
            HOME=/tmp /tmp/bazel-oracle --nosystem_rc --output_user_root=/tmp/blaze-oracle-ur --output_base=/tmp/blaze-oracle-out shutdown) && \
        set -- /tmp/blaze-oracle-ur/install/*/ && \
        test "$#" -eq 1 && test -d "$1" && test -f "$1/install_base_key" && test -f "$1/A-server.jar" && \
        rm -rf /tmp/bazel-oracle /tmp/blaze-oracle-ws /tmp/blaze-oracle-out; \
    fi

RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/tmp/blaze-target \
    mkdir -p /out/usr/local/bin && \
    if [ "${TARGETARCH}" = "amd64" ]; then \
        set -- /tmp/blaze-oracle-ur/install/*/ && \
        test "$#" -eq 1 && test -d "$1" && test -f "$1/install_base_key" && test -f "$1/A-server.jar" && \
        ORACLE_INSTALL_BASE="${1%/}" && \
        git init /tmp/blaze-src && \
        git -C /tmp/blaze-src remote add origin https://github.com/liamwarfield/blaze.git && \
        git -C /tmp/blaze-src fetch --depth 1 origin "${BLAZE_COMMIT}" && \
        git -C /tmp/blaze-src checkout --detach FETCH_HEAD && \
        (cd /tmp/blaze-src && \
            CARGO_TARGET_DIR=/tmp/blaze-target \
            BLAZE_ORACLE_INSTALL_BASE="${ORACLE_INSTALL_BASE}" \
            cargo build --release --bin blaze) && \
        strip /tmp/blaze-target/release/blaze && \
        install -m 0755 /tmp/blaze-target/release/blaze /out/usr/local/bin/blaze && \
        HOME=/tmp /out/usr/local/bin/blaze --nosystem_rc --output_user_root=/tmp/blaze-smoke version && \
        rm -rf /tmp/blaze-src /tmp/blaze-oracle-ur /tmp/blaze-smoke; \
    fi

# --- Shared base toolchain stage (eri-restate-* and github-runner) --------
FROM ubuntu:26.04 AS base-toolchain-common

ENV DEBIAN_FRONTEND=noninteractive \
    GIT_TERMINAL_PROMPT=0

# Install base utilities, build tools, certificates, Python, and CLI prerequisites
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    rm -f /etc/apt/apt.conf.d/docker-clean && \
    apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    wget \
    bash \
    bubblewrap \
    git \
    make \
    jq \
    ripgrep \
    tar \
    gzip \
    tzdata \
    python3 \
    openssh-client \
    postgresql-client \
    gcc \
    g++ \
    libc6-dev \
    libatomic1 \
    pkg-config \
    libespeak-ng-dev

# Postgres 19 server + pgvector for hermetic Go store tests (pkg/pgtest finds /usr/lib/postgresql/19/bin).
# createcluster.d stops the Debian postinst from creating a main cluster, so the image ships no data dir or service.
# The hold keeps the existing postgresql-client metapackage on the distro client instead of PGDG's newest major.
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    apt-mark hold postgresql-client && \
    mkdir -p -m 755 /etc/apt/keyrings /etc/postgresql-common/createcluster.d && \
    echo "create_main_cluster = false" > /etc/postgresql-common/createcluster.d/00-no-main-cluster.conf && \
    curl -fsSL https://www.postgresql.org/media/keys/ACCC4CF8.asc -o /etc/apt/keyrings/pgdg.asc && \
    chmod go+r /etc/apt/keyrings/pgdg.asc && \
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/pgdg.asc] https://apt.postgresql.org/pub/repos/apt resolute-pgdg main" > /etc/apt/sources.list.d/pgdg.list && \
    apt-get update && apt-get install -y --no-install-recommends postgresql-19 postgresql-19-pgvector && \
    apt-mark unhold postgresql-client && \
    rm -rf /var/lib/postgresql/19 /etc/postgresql/19 && \
    /usr/lib/postgresql/19/bin/initdb --version && \
    psql --version

# Install Google Chrome Stable (shared by eri-restate for headless UI screenshots/e2e and github-runner for CI)
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    mkdir -p -m 755 /etc/apt/keyrings && \
    curl -fsSL https://dl.google.com/linux/linux_signing_key.pub -o /etc/apt/keyrings/google-chrome.asc && \
    chmod go+r /etc/apt/keyrings/google-chrome.asc && \
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/google-chrome.asc] https://dl.google.com/linux/chrome/deb/ stable main" > /etc/apt/sources.list.d/google-chrome.list && \
    apt-get update && apt-get install -y --no-install-recommends google-chrome-stable && \
    google-chrome --version

# Copy Go SDK, golangci-lint, Node.js 26 LTS, Atlas, and shared CLI binaries
COPY --link --from=go-tools-builder /usr/local/go /usr/local/go
COPY --link --from=golangci/golangci-lint:v2.16.0 /usr/bin/golangci-lint /usr/local/bin/golangci-lint
COPY --link --from=node:26-bookworm-slim /usr/local/bin/node /usr/local/bin/node
COPY --link --from=node:26-bookworm-slim /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm && \
    ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx && \
    node --version && \
    npm --version
COPY --link --chmod=0755 --from=arigaio/atlas:1.4.8 /atlas /usr/local/bin/atlas
COPY --link --from=go-tools-builder /out/shared/bin/ /usr/local/bin/
COPY --link --from=registry.k8s.io/kubectl:v1.37.4 /bin/kubectl /usr/local/bin/kubectl
COPY --link --from=gcr.io/go-containerregistry/crane:v0.22.1 /ko-app/crane /usr/local/bin/crane
COPY --link --from=cli-tools /out-shared/usr/local/bin/ /usr/local/bin/
COPY --link --from=blaze-builder /out/usr/local/bin/ /usr/local/bin/
COPY --link --from=npm-aerial-ui-lint /opt/aerial-ui-lint /opt/aerial-ui-lint
RUN ln -s /opt/aerial-ui-lint/node_modules/.bin/aerial-ui-lint /usr/local/bin/aerial-ui-lint && \
    /usr/local/bin/aerial-ui-lint --help

# --- amd64 base toolchain (Rust Blaze only; no Java Bazel / bazelisk) ----
FROM base-toolchain-common AS base-toolchain-amd64

ENV BLAZE_SERVER_MODE=daemon

RUN test -x /usr/local/bin/blaze && \
    ln -sfn /usr/local/bin/blaze /usr/local/bin/bazel && \
    test ! -e /usr/local/bin/bazelisk && \
    test ! -e /usr/local/bin/bazel-real && \
    test ! -e /opt/bazel-cache && \
    test ! -e /opt/bazel-install

# --- arm64 base toolchain (fallback to bazelisk + Java Bazel) -------------
FROM base-toolchain-common AS base-toolchain-arm64

ENV BAZELISK_HOME=/opt/bazel-cache

# Pre-warm Bazelisk cache using the repository's canonical .bazelversion
RUN --mount=type=bind,from=repo,source=.bazelversion,target=/tmp/.bazelversion \
    BAZEL_VERSION="$(tr -d '[:space:]' < /tmp/.bazelversion)" && \
    BAZELISK_HOME=/opt/bazel-cache USE_BAZEL_VERSION="${BAZEL_VERSION}" /usr/local/bin/bazelisk version && \
    chown -R 1000:1000 /opt/bazel-cache && \
    chmod -R go+rX /opt/bazel-cache

# Pre-extract Bazel's embedded JDK and A-server.jar as UID/GID 1000:1000 and symlink bazel-real
# so arm64 eri-restate-* can use startup --output_user_root=/opt/bazel-install.
RUN --mount=type=bind,from=repo,source=.bazelversion,target=/tmp/.bazelversion \
    BAZEL_VERSION="$(tr -d '[:space:]' < /tmp/.bazelversion)" && \
    mkdir -p /opt/bazel-install /tmp/bazel-init-ws /tmp/bazel-init-out && \
    touch /tmp/bazel-init-ws/MODULE.bazel && \
    chown -R 1000:1000 /opt/bazel-install /tmp/bazel-init-ws /tmp/bazel-init-out && \
    (cd /tmp/bazel-init-ws && \
        setpriv --reuid=1000 --regid=1000 --init-groups env HOME=/tmp \
            BAZELISK_HOME=/opt/bazel-cache USE_BAZEL_VERSION="${BAZEL_VERSION}" \
            /usr/local/bin/bazelisk --nosystem_rc --output_user_root=/opt/bazel-install --output_base=/tmp/bazel-init-out info release) && \
    ls /opt/bazel-install/install/*/A-server.jar >/dev/null && \
    (cd /tmp/bazel-init-ws && \
        setpriv --reuid=1000 --regid=1000 --init-groups env HOME=/tmp \
            BAZELISK_HOME=/opt/bazel-cache USE_BAZEL_VERSION="${BAZEL_VERSION}" \
            /usr/local/bin/bazelisk --nosystem_rc --output_user_root=/opt/bazel-install --output_base=/tmp/bazel-init-out shutdown) && \
    rm -rf /tmp/bazel-init-ws /tmp/bazel-init-out && \
    chmod -R go+rX /opt/bazel-install && \
    set -- /opt/bazel-cache/downloads/metadata/bazelbuild/bazel-${BAZEL_VERSION}-* && \
    test -f "$1" && \
    BAZEL_REAL="/opt/bazel-cache/downloads/sha256/$(cat "$1")/bin/bazel" && \
    test -x "${BAZEL_REAL}" && \
    ln -sfn "${BAZEL_REAL}" /usr/local/bin/bazel-real && \
    test -x /usr/local/bin/bazel-real

FROM base-toolchain-${TARGETARCH} AS base-toolchain

ENV GOCACHE=/data/cache/go-build \
    GOPATH=/data/cache/go \
    GOMODCACHE=/data/cache/go/pkg/mod \
    GOLANGCI_LINT_CACHE=/data/cache/golangci-lint \
    PNPM_STORE_DIR=/data/cache/pnpm/store \
    XDG_CACHE_HOME=/data/cache \
    GOFLAGS=-trimpath \
    PLAYWRIGHT_CHROME_PATH=/usr/bin/google-chrome

# --- Shared eri-restate runtime stage (no Rust, no agent CLIs) ------------
FROM base-toolchain AS eri-common

ARG TARGETARCH

# Playwright Chromium runtime libs + CI-matching fonts for the console e2e suite (turns run without root, so they can't apt-get at runtime)
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    --mount=type=cache,target=/var/lib/apt,sharing=locked \
    apt-get update && apt-get install -y --no-install-recommends \
    libasound2t64 \
    libatk-bridge2.0-0t64 \
    libatk1.0-0t64 \
    libatspi2.0-0t64 \
    libcairo2 \
    libcups2t64 \
    libdbus-1-3 \
    libdrm2 \
    libgbm1 \
    libglib2.0-0t64 \
    libnspr4 \
    libnss3 \
    libpango-1.0-0 \
    libx11-6 \
    libxcb1 \
    libxcomposite1 \
    libxdamage1 \
    libxext6 \
    libxfixes3 \
    libxkbcommon0 \
    libxrandr2 \
    libfontconfig1 \
    libfreetype6 \
    fonts-liberation \
    fonts-noto-color-emoji \
    fonts-ipafont-gothic \
    fonts-wqy-zenhei \
    fonts-tlwg-loma-otf \
    fonts-freefont-ttf \
    xfonts-scalable

# Configure default SSH client to include the config copied to /data/ssh by the ssh-bootstrap initContainer
RUN mkdir -p -m 0755 /etc/ssh/ssh_config.d && \
    echo "Include /data/ssh/config" > /etc/ssh/ssh_config.d/aerial.conf && \
    chmod 0644 /etc/ssh/ssh_config.d/aerial.conf

COPY --link --from=1password/op:2 /usr/local/bin/op /usr/local/bin/op
COPY --link --from=ghcr.io/fluxcd/flux-cli:v2.10.1 /usr/local/bin/flux /usr/local/bin/flux
COPY --link --from=cli-tools /out-eri/usr/local/bin/ /usr/local/bin/

ENV PATH="/opt/harness/bin:/opt/rust/cargo/bin:/opt/npm-global/bin:/usr/local/go/bin:/data/cache/go/bin:/root/go/bin:${PATH}" \
    RUSTUP_HOME="/opt/rust/rustup" \
    CARGO_HOME="/data/cache/cargo" \
    AGY_CLI_DISABLE_AUTO_UPDATE=true \
    LINK_AUTH_FILE="/data/runtimes/discord/.config/link-cli-nodejs/config.json"

# /etc/bazel.bazelrc ships conservative standalone defaults (sized for 2-vCPU / 8 GiB nodes) and may be overridden by a cluster-specific bazel-agent-rc ConfigMap.
RUN echo 'rewrite https://ghcr.io/token(.*) http://127.0.0.1:4028/internal/github-ghcr-token$1' > /etc/bazel-downloader.cfg && \
    { \
        if [ "${TARGETARCH}" != "amd64" ]; then \
            printf '%s\n' \
                'startup --output_user_root=/opt/bazel-install' \
                'startup --host_jvm_args=-Xmx1g'; \
        fi; \
        printf '%s\n' \
            'common --repository_cache=/data/cache/bazel-repo-cache' \
            'common --repo_contents_cache=/data/cache/bazel-repo-contents' \
            'common --experimental_repository_cache_hardlinks' \
            'common --repo_contents_cache_gc_max_age=0' \
            'build --jobs=1' \
            'build --local_resources=cpu=1' \
            'build --local_resources=memory=1024' \
            'build --worker_max_instances=1' \
            'build --sandbox_base=/tmp' \
            'build --disk_cache=/data/cache/bazel-disk' \
            'build --experimental_disk_cache_gc_max_size=3G' \
            'test --local_test_jobs=1'; \
    } > /etc/bazel.bazelrc && \
    chmod 0644 /etc/bazel-downloader.cfg /etc/bazel.bazelrc

# Copy decoupled superpowers skills
COPY --link --from=superpowers /opt/skills /opt/skills
COPY --link --from=superpowers /opt/superpowers /opt/superpowers

WORKDIR /app

RUN ln -s /usr/local/bin/hook-guard /usr/local/bin/share-guard && \
    ln -s /usr/local/bin/hook-guard /usr/local/bin/live-state-guard && \
    ln -s /usr/local/bin/hook-guard /usr/local/bin/schedule-guard && \
    ln -s /usr/local/bin/hook-guard /usr/local/bin/batch-guard && \
    ln -s /usr/local/bin/hook-guard /usr/local/bin/search-guard && \
    ln -sf /usr/local/bin/hook-guard /usr/local/bin/commit-guard

EXPOSE 9080 4028

ENTRYPOINT ["/app/eri-restate"]

# --- Unified eri-restate base target (harness & Rust via OCI ImageVolumes) -
FROM eri-common AS eri-restate

# --- Composable OCI ImageVolume targets (mounted at /opt/harness, /opt/rust)
FROM scratch AS harness-agy
COPY --link --from=cli-tools /out-agy/usr/local/bin/ /bin/

FROM scratch AS harness-muse
COPY --link --from=cli-tools /out-muse/usr/local/bin/ /bin/

FROM scratch AS harness-claude
COPY --link --from=npm-claude /opt/npm-global/ /

FROM scratch AS harness-codex
COPY --link --from=npm-codex /opt/npm-global/ /

FROM scratch AS toolchain-rust
COPY --link --from=rust-builder /usr/local/rustup /rustup
COPY --link --from=rust-builder /usr/local/cargo /cargo
COPY --link --from=cli-tools /out-rust/usr/local/bin/cargo-llvm-cov /cargo/bin/cargo-llvm-cov
