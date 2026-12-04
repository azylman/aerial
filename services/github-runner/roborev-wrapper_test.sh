#!/usr/bin/env bash
set -euo pipefail

# Locate data files under Bazel runfiles or direct repo execution.
find_data_file() {
  local rel="$1"
  for candidate in "${rel}" "${RUNFILES_DIR:-}/_main/${rel}" "${TEST_SRCDIR:-}/_main/${rel}"; do
    [[ -n "${candidate}" && -f "${candidate}" ]] && { printf '%s\n' "${candidate}"; return 0; }
  done
  echo "missing data file: ${rel}" >&2; return 1
}

WRAPPER_PATH=$(find_data_file "services/github-runner/roborev-wrapper.sh")
CONFIG_PATH=$(find_data_file "services/github-runner/roborev-config.toml")

# Verify expected panels exist in roborev-config.toml.
for section in "[review.panels.ci-no-tests]" "[review.panels.ci-medium-no-tests]"; do
  grep -Fqx "${section}" "${CONFIG_PATH}" || { echo "FAIL [config]: missing ${section}" >&2; exit 1; }
done

# Sourcing the wrapper must not execute main or fail.
# shellcheck source=services/github-runner/roborev-wrapper.sh
source "${WRAPPER_PATH}"

assert_panel() {
  local name="$1" expected="$2" input="$3" got
  got=$(select_panel <<<"${input}")
  [[ "${got}" == "${expected}" ]] || { echo "FAIL [${name}]: expected '${expected}', got '${got}'" >&2; exit 1; }
}

while IFS='|' read -r name expected input; do
  [[ -z "${name}" ]] && continue
  assert_panel "${name}" "${expected}" "${input//\\n/$'\n'}"
done <<'EOF'
empty input|ci|
whitespace input|ci|\n  \n
root schema.sql|ci-medium-no-tests|schema.sql
nested schema.sql|ci-medium-no-tests|services/eri/pkg/db/schema.sql
uppercase schema.sql|ci-medium-no-tests|services/eri/pkg/db/SCHEMA.SQL
infisical-mcp|ci-medium-no-tests|mcp/infisical-mcp/main.go
github workflow|ci-medium-no-tests|.github/workflows/docker-publish.yml
k8s manifest|ci-medium-no-tests|k8s/apps.yaml
webhook path|ci-medium-no-tests|services/eri/pkg/queue/webhook.go
k8sauth path|ci-medium-no-tests|pkg/k8sauth/auth.go
egress-proxy|ci-medium-no-tests|services/egress-proxy/cmd/main.go
sanitizer|ci-medium-no-tests|pkg/sanitizer/sanitizer.go
github-runner|ci-medium-no-tests|services/github-runner/roborev-wrapper.sh
nixos|ci-medium-no-tests|nixos/hosts/node.nix
aerial-pr.sh|ci-medium-no-tests|scripts/aerial-pr.sh
ssh config|ci-medium-no-tests|ssh/config
worker.go|ci-no-tests|services/eri/pkg/queue/worker.go
authoring doc (strip author)|ci-no-tests|.agents/skills/discord/vanadis-build-orchestration/references/vanadis-build-authoring.md
go test|ci|services/eri/pkg/queue/worker.go\nservices/eri/pkg/queue/worker_test.go
shell test|ci|scripts/verify_test.sh
js cjs test|ci|web/app.test.cjs
ts test|ci|web/src/App.test.ts
tsx spec|ci|web/src/App.spec.tsx
python test prefix|ci|py/test_runner.py
python test suffix|ci|py/runner_test.py
rust tests dir|ci|senses/tests/integration.rs
rust test suffix|ci|senses/src/stt_test.rs
kotlin test|ci|android/app/src/test/java/MainTest.kt
androidtest dir|ci|android/app/src/androidTest/java/UiHelper.kt
mixed diff with test|ci-medium|services/eri/pkg/queue/worker.go\nservices/eri/pkg/queue/worker_test.go\nk8s/apps.yaml
sensitive test file|ci-medium|services/github-runner/roborev-wrapper_test.sh
EOF

# Missing base/head metadata fallback in main -> --panel ci
(
  tmp_dir=$(mktemp -d); args_log="${tmp_dir}/run_real_args.log"
  trap 'rm -rf "${tmp_dir}"' EXIT; cd "${tmp_dir}"
  export GITHUB_HEAD_REF="" GITHUB_BASE_REF="" GITHUB_EVENT_PATH=""
  run_real() { [[ "${1:-}" == "review" ]] && printf '%s\n' "$*" >"${args_log}"; return 0; }
  (main ci review >/dev/null 2>&1)
  grep -Eq -- '--panel ci( |$)' "${args_log}" || { echo "FAIL [main fallback]: $(cat "${args_log}" 2>/dev/null || true)" >&2; exit 1; }
)

echo "PASS: all roborev wrapper tests passed."
