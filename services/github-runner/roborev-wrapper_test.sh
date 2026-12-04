#!/usr/bin/env bash
set -euo pipefail

# Locate data files under Bazel runfiles or direct repo execution.
find_data_file() {
  local rel="$1"
  if [[ -f "${rel}" ]]; then
    printf '%s\n' "${rel}"
    return 0
  fi
  if [[ -n "${RUNFILES_DIR:-}" && -f "${RUNFILES_DIR}/_main/${rel}" ]]; then
    printf '%s\n' "${RUNFILES_DIR}/_main/${rel}"
    return 0
  fi
  if [[ -n "${TEST_SRCDIR:-}" && -f "${TEST_SRCDIR}/_main/${rel}" ]]; then
    printf '%s\n' "${TEST_SRCDIR}/_main/${rel}"
    return 0
  fi
  echo "missing data file: ${rel}" >&2
  return 1
}

WRAPPER_PATH=$(find_data_file "services/github-runner/roborev-wrapper.sh")
CONFIG_PATH=$(find_data_file "services/github-runner/roborev-config.toml")

# Sourcing the wrapper must not execute main or fail.
# shellcheck source=services/github-runner/roborev-wrapper.sh
source "${WRAPPER_PATH}"

assert_panel() {
  local name="$1"
  local expected="$2"
  local input="$3"
  local got
  got=$(printf '%s' "${input}" | select_panel)
  if [[ "${got}" != "${expected}" ]]; then
    echo "FAIL [${name}]: expected '${expected}', got '${got}'" >&2
    exit 1
  fi
}

# Sensitive paths -> ci-medium
assert_panel "root schema.sql" "ci-medium" $'schema.sql\n'
assert_panel "nested schema.sql" "ci-medium" $'services/eri/pkg/db/schema.sql\n'
assert_panel "uppercase schema.sql" "ci-medium" $'services/eri/pkg/db/SCHEMA.SQL\n'
assert_panel "infisical-mcp" "ci-medium" $'mcp/infisical-mcp/main.go\n'
assert_panel "github workflow" "ci-medium" $'.github/workflows/docker-publish.yml\n'
assert_panel "k8s manifest" "ci-medium" $'k8s/apps.yaml\n'
assert_panel "webhook path" "ci-medium" $'services/eri/pkg/queue/webhook.go\n'
assert_panel "k8sauth path" "ci-medium" $'pkg/k8sauth/auth.go\n'
assert_panel "github_auth path" "ci-medium" $'services/synapse/internal/router/github_auth.go\n'

# Non-sensitive paths -> ci
assert_panel "worker.go" "ci" $'services/eri/pkg/queue/worker.go\n'
assert_panel "authoring doc (strip author)" "ci" $'.agents/skills/discord/vanadis-build-orchestration/references/vanadis-build-authoring.md\n'
assert_panel "empty input" "ci" ""

# Mixed diff (non-sensitive + sensitive) -> ci-medium
assert_panel "mixed diff" "ci-medium" $'services/eri/pkg/queue/worker.go\n.agents/skills/discord/vanadis-build-orchestration/references/vanadis-build-authoring.md\nk8s/apps.yaml\n'

# Verify roborev-config.toml defines default-medium subagent and ci-medium panel
grep -q '^\[review\.subagents\.default-medium\]$' "${CONFIG_PATH}" || {
  echo "FAIL: missing [review.subagents.default-medium] in ${CONFIG_PATH}" >&2
  exit 1
}
grep -q '^\[review\.panels\.ci-medium\]$' "${CONFIG_PATH}" || {
  echo "FAIL: missing [review.panels.ci-medium] in ${CONFIG_PATH}" >&2
  exit 1
}
grep -q '^members = \["default-medium", "test-value"\]$' "${CONFIG_PATH}" || {
  echo "FAIL: [review.panels.ci-medium] missing expected members in ${CONFIG_PATH}" >&2
  exit 1
}

echo "PASS: all roborev wrapper and config tests passed."
