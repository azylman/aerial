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

# Sourcing the wrapper must not execute main or fail.
# shellcheck source=services/github-runner/roborev-wrapper.sh
source "${WRAPPER_PATH}"

assert_panel() {
  local name="$1"
  local expected="$2"
  local input="$3"
  local got
  got=$(select_panel <<<"${input}")
  if [[ "${got}" != "${expected}" ]]; then
    echo "FAIL [${name}]: expected '${expected}', got '${got}'" >&2
    exit 1
  fi
}

# Sensitive paths -> ci-medium
assert_panel "root schema.sql" "ci-medium" "schema.sql"
assert_panel "nested schema.sql" "ci-medium" "services/eri/pkg/db/schema.sql"
assert_panel "uppercase schema.sql" "ci-medium" "services/eri/pkg/db/SCHEMA.SQL"
assert_panel "infisical-mcp" "ci-medium" "mcp/infisical-mcp/main.go"
assert_panel "github workflow" "ci-medium" ".github/workflows/docker-publish.yml"
assert_panel "k8s manifest" "ci-medium" "k8s/apps.yaml"
assert_panel "webhook path" "ci-medium" "services/eri/pkg/queue/webhook.go"
assert_panel "k8sauth path" "ci-medium" "pkg/k8sauth/auth.go"

# Non-sensitive paths -> ci
assert_panel "worker.go" "ci" "services/eri/pkg/queue/worker.go"
assert_panel "authoring doc (strip author)" "ci" ".agents/skills/discord/vanadis-build-orchestration/references/vanadis-build-authoring.md"

# Mixed diff (non-sensitive + sensitive) -> ci-medium
assert_panel "mixed diff" "ci-medium" $'services/eri/pkg/queue/worker.go\n.agents/skills/discord/vanadis-build-orchestration/references/vanadis-build-authoring.md\nk8s/apps.yaml'

# Missing base/head metadata fallback in main -> --panel ci
(
  tmp_dir=$(mktemp -d)
  args_log="${tmp_dir}/run_real_args.log"
  trap 'rm -rf "${tmp_dir}"' EXIT
  cd "${tmp_dir}"
  export GITHUB_HEAD_REF="" GITHUB_BASE_REF="" GITHUB_EVENT_PATH=""
  run_real() {
    if [[ "${1:-}" == "review" ]]; then
      printf '%s\n' "$*" >"${args_log}"
    fi
    return 0
  }
  (main ci review >/dev/null 2>&1)
  if ! grep -Eq -- '--panel ci( |$)' "${args_log}"; then
    echo "FAIL [main missing-metadata fallback]: expected '--panel ci', got '$(cat "${args_log}" 2>/dev/null || true)'" >&2
    exit 1
  fi
)

echo "PASS: all roborev wrapper tests passed."
