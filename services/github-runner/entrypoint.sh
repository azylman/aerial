#!/usr/bin/env bash
set -euo pipefail
run_as_ubuntu() { setpriv --reuid=ubuntu --regid=ubuntu --init-groups env -u RUNNER_ALLOW_RUNASROOT HOME=/home/ubuntu USER=ubuntu LOGNAME=ubuntu "$@"; }
sanitize_slot_scope() { local s="${1:-default}"; s="${s//[^a-zA-Z0-9._-]/-}"; echo "${s:-default}"; }
acquire_bazel_slot() {
  [[ ",${RUNNER_LABELS:-}," == *",ci,"* || ",${RUNNER_LABELS:-}," == *",deploy,"* ]] || return 0
  local base="${BAZEL_SLOTS_ROOT:-/cache/bazel-slots}" count="${BAZEL_SLOT_COUNT:-14}" uhome="${UBUNTU_HOME:-/home/ubuntu}" scope root i lf
  scope="$(sanitize_slot_scope "${TARGET_REPO:-default}")"; root="${base}/${scope}"
  mkdir -p "${base}" "${root}"; chown -h 1000:1000 "${base}" "${root}" 2>/dev/null || true
  for ((i = 0; i < count; i++)); do
    lf="${root}/slot-${i}.lock"; exec 9>>"${lf}"
    if flock -n 9; then
      printf '%s\n' "${HOSTNAME:-unknown}" > "${lf}"; BAZEL_SLOT_DIR="${root}/slot-${i}"
      mkdir -p "${BAZEL_SLOT_DIR}" "${uhome}"
      printf 'startup --output_base=%s\n' "${BAZEL_SLOT_DIR}" > "${uhome}/.bazelrc"
      chown -h 1000:1000 "${BAZEL_SLOT_DIR}" "${uhome}/.bazelrc" 2>/dev/null || true
      echo "Acquired warm Bazel slot: ${BAZEL_SLOT_DIR}"; return 0
    fi
    exec 9>&-
  done
  exec 9>&- 2>/dev/null || true; BAZEL_SLOT_DIR=""
  echo "All ${count} Bazel slots busy for ${scope}; falling back to ephemeral output_base"
}
resolve_bazel_bin() {
  [[ -n "${BAZEL_BIN:-}" && -x "${BAZEL_BIN}" ]] && { echo "${BAZEL_BIN}"; return 0; }
  local bh="${BAZELISK_HOME:-/opt/bazel-cache}" wd="${RUNNER_WORK_DIR:-/actions-runner/_work}" vf ver c
  for vf in "${wd}"/*/*/.bazelversion; do
    [ -f "${vf}" ] || continue; ver="$(tr -d '[:space:]' < "${vf}")"; [ -n "${ver}" ] || continue
    for c in "${bh}"/downloads/bazelbuild/bazel-"${ver}"-*/bin/bazel; do [ -x "${c}" ] && { echo "${c}"; return 0; }; done
  done
  for c in "${bh}"/downloads/bazelbuild/*/bin/bazel; do [ -x "${c}" ] && { echo "${c}"; return 0; }; done
  return 1
}
release_bazel_slot() {
  if [[ -n "${BAZEL_SLOT_DIR:-}" && -f "${BAZEL_SLOT_DIR}/server/server.pid.txt" ]]; then
    local b; b="$(resolve_bazel_bin || true)"
    [ -n "${b}" ] && run_as_ubuntu timeout 10 "${b}" --output_base="${BAZEL_SLOT_DIR}" shutdown 9>&- 2>/dev/null || true
  fi
  exec 9>&- 2>/dev/null || true; BAZEL_SLOT_DIR=""
}
prune_stale_bazel_slots() {
  local base="${BAZEL_SLOTS_ROOT:-/cache/bazel-slots}" lf sd; [ -d "${base}" ] || return 0
  for lf in "${base}"/*/*.lock; do
    [ -e "${lf}" ] || continue; sd="${lf%.lock}"
    ( flock -n 8 || exit 0; [ -d "${sd}" ] && [ -n "$(find "${lf}" -maxdepth 0 -mtime +3 2>/dev/null)" ] && rm -rf "${sd}" ) 8<"${lf}" 2>/dev/null || true
  done
}
cleanup() {
  [[ "${CLEANED_UP:-0}" -eq 1 ]] && return 0; CLEANED_UP=1
  if [[ ",${RUNNER_LABELS:-}," == *",roborev,"* ]] && [ -x /usr/local/bin/roborev.real ]; then
    run_as_ubuntu env -u GITHUB_PAT -u GH_TOKEN -u GITHUB_TOKEN /usr/local/bin/roborev.real daemon stop 2>/dev/null || true
  fi
  release_bazel_slot
}

on_signal() {
  echo "Caught signal, stopping runner..."
  [ -n "${RUNNER_PID:-}" ] && { kill "${RUNNER_PID}" 2>/dev/null || true; wait "${RUNNER_PID}" 2>/dev/null || true; }
  cleanup; exit 0
}
launch_runner() {
  local run_env=(); [[ ",${RUNNER_LABELS:-}," == *",ci,"* || ",${RUNNER_LABELS:-}," == *",deploy,"* ]] && run_env=(-u GITHUB_PAT)
  run_as_ubuntu env "${run_env[@]}" "${RUNNER_CMD:-./run.sh}" 9>&- &
  RUNNER_PID=$!
}

main() {
  unset OPENAI_API_KEY || true; chmod 0755 /root
  mkdir -p /root/.roborev /root/.claude/projects /root/.config/muse/sessions && chmod 0700 /root/.roborev /root/.claude /root/.config/muse
  find /root/.claude/projects /root/.config/muse/sessions -type f -mtime +14 -delete 2>/dev/null || true
  echo '{"hasCompletedOnboarding":true}' > /root/.claude.json && chmod 0600 /root/.claude.json
  install -o 1000 -g 1000 -m 0600 /etc/claude-settings.json /root/.claude/settings.json
  [ -s /root/.config/muse/settings.json ] || { echo '{"schema_version":1}' > /root/.config/muse/settings.json && chmod 0600 /root/.config/muse/settings.json; }
  : > /actions-runner/.env && chmod 0600 /actions-runner/.env
  seed_file() { for s in "/local/$1" "/secrets/$1" "${3:-}"; do [ -n "$s" ] && [ -s "$s" ] && install -o 1000 -g 1000 -m 0600 "$s" "$2" && return 0; done; return 1; }
  if seed_file claude-oauth-token /root/.roborev/claude-oauth-token; then
    CLAUDE_CODE_OAUTH_TOKEN=$(tr -d '\r\n' < /root/.roborev/claude-oauth-token); export CLAUDE_CODE_OAUTH_TOKEN
    echo "CLAUDE_CODE_OAUTH_TOKEN=${CLAUDE_CODE_OAUTH_TOKEN}" >> /actions-runner/.env
  fi
  seed_file muse-auth.json /root/.config/muse/auth.json || true
  seed_file roborev-config.toml /root/.roborev/config.toml /etc/roborev/config.toml || true
  seed_file postgres-password /root/.roborev/postgres-password || sed -i '/^\[sync\]/,/^interval = .*/d' /root/.roborev/config.toml
  RUNNER_LABELS="${RUNNER_LABELS:-self-hosted,roborev}"; echo "${PATH}" > /actions-runner/.path
  if [ -d "/cache" ]; then
    mkdir -p /data /cache/go-build /cache/go/pkg/mod /cache/pip /cache/golangci-lint /cache/cargo-target /cache/npm /cache/buildx-config /cache/bazel-repo-contents /cache/bazel-repo-cache
    ln -sfn /cache /data/cache
    chown -h 1000:1000 /data/cache /cache /cache/go-build /cache/go /cache/go/pkg /cache/go/pkg/mod /cache/pip /cache/golangci-lint /cache/cargo-target /cache/npm /cache/buildx-config /cache/bazel-repo-contents /cache/bazel-repo-cache 2>/dev/null || true
    if [ -z "$(find /cache -maxdepth 1 -name .last-trim -mmin -360 2>/dev/null)" ]; then
      touch /cache/.last-trim 2>/dev/null || true; find /cache/go-build /cache/golangci-lint -maxdepth 2 -type f -mmin +1440 -delete 2>/dev/null || true; prune_stale_bazel_slots
    fi
    printf '%s\n' GOCACHE=/data/cache/go-build GOPATH=/data/cache/go GOMODCACHE=/data/cache/go/pkg/mod GOLANGCI_LINT_CACHE=/data/cache/golangci-lint GOFLAGS=-trimpath PIP_CACHE_DIR=/cache/pip RUSTUP_HOME=/usr/local/rustup CARGO_HOME=/usr/local/cargo CARGO_TARGET_DIR=/cache/cargo-target NPM_CONFIG_CACHE=/cache/npm BAZELISK_HOME=/opt/bazel-cache >> /actions-runner/.env
    acquire_bazel_slot
  fi
  if [ -S "/var/run/docker.sock" ]; then DOCKER_GID=$(stat -c '%g' /var/run/docker.sock 2>/dev/null || true); [ -n "${DOCKER_GID}" ] && [ "${DOCKER_GID}" != "0" ] && groupadd -for -g "${DOCKER_GID}" hostdocker 2>/dev/null && usermod -aG hostdocker ubuntu 2>/dev/null || true; fi
  chown -h 1000:1000 /root/.roborev /root/.roborev/config.toml /root/.claude /root/.claude/projects /root/.claude.json /root/.config /root/.config/muse /root/.config/muse/sessions /root/.config/muse/settings.json /root/.docker /root/.docker/buildx /root/.docker/buildx/instances /home/ubuntu /home/ubuntu/.config /home/ubuntu/.local /home/ubuntu/.local/share /actions-runner/.env /actions-runner/.path /actions-runner/_work 2>/dev/null || true
  trap on_signal SIGTERM SIGINT; trap cleanup EXIT; cd /actions-runner; echo "Starting runner..."
  launch_runner; RUNNER_EXIT=0; wait "${RUNNER_PID}" || RUNNER_EXIT=$?; cleanup; exit "${RUNNER_EXIT}"
}
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then main "$@"; fi
