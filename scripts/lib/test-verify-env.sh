#!/usr/bin/env bash
# Sourced by scripts/test-verify.sh: hermetic-go-env.sh downloader config tests.

(
    DL_BACKUP=""
    if [ -f /tmp/aerial-bazel-downloader.cfg ]; then
        DL_BACKUP="$TMPDIR_TEST/aerial-bazel-downloader.cfg.bak"
        cp /tmp/aerial-bazel-downloader.cfg "$DL_BACKUP"
    fi
    trap '[ -n "$DL_BACKUP" ] && cp "$DL_BACKUP" /tmp/aerial-bazel-downloader.cfg || rm -f /tmp/aerial-bazel-downloader.cfg' EXIT

    DL_REPO="$TMPDIR_TEST/dl-repo"
    DL_HOME="$TMPDIR_TEST/dl-home"
    DL_BIN="$TMPDIR_TEST/dl-bin"
    mkdir -p "$DL_REPO/services/eri/pkg/db" "$DL_HOME" "$DL_BIN"
    touch "$DL_REPO/MODULE.bazel" "$DL_REPO/MODULE.bazel.lock"
    echo 'exports_files(["schema.sql"])' > "$DL_REPO/services/eri/pkg/db/BUILD.bazel"
    printf '#!/usr/bin/env bash\nexit 0\n' > "$DL_BIN/curl"
    printf '#!/usr/bin/env bash\nexit 0\n' > "$DL_BIN/bazel"
    printf '#!/usr/bin/env bash\nexit 0\n' > "$DL_BIN/gazelle"
    chmod +x "$DL_BIN/curl" "$DL_BIN/bazel" "$DL_BIN/gazelle"

    # shellcheck source=scripts/lib/hermetic-go-env.sh
    . "$REPO_ROOT/scripts/lib/hermetic-go-env.sh"

    echo 'common --downloader_config=/tmp/aerial-bazel-downloader.cfg' > "$DL_HOME/.bazelrc"
    rm -f /tmp/aerial-bazel-downloader.cfg
    HOME="$DL_HOME" DOCKER_CONFIG="$TMPDIR_TEST/no-docker" PATH="$DL_BIN:$PATH" ensure_bazel_build_files "$DL_REPO"
    [ -f /tmp/aerial-bazel-downloader.cfg ] && [ "$(grep -c -- '--downloader_config=' "$DL_HOME/.bazelrc")" -eq 1 ] \
        && pass "hermetic-go-env.sh recreates missing /tmp downloader config without duplicating .bazelrc" \
        || fail "hermetic-go-env.sh should recreate missing /tmp downloader config"

    echo 'common --downloader_config=/custom/user.cfg' > "$DL_HOME/.bazelrc"
    rm -f /tmp/aerial-bazel-downloader.cfg
    HOME="$DL_HOME" DOCKER_CONFIG="$TMPDIR_TEST/no-docker" PATH="$DL_BIN:$PATH" ensure_bazel_build_files "$DL_REPO"
    [ ! -f /tmp/aerial-bazel-downloader.cfg ] && [ "$(cat "$DL_HOME/.bazelrc")" = "common --downloader_config=/custom/user.cfg" ] \
        && pass "hermetic-go-env.sh preserves user-supplied --downloader_config" \
        || fail "hermetic-go-env.sh should preserve user-supplied --downloader_config"
)
