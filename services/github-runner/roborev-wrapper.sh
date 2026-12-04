#!/usr/bin/env bash
set -euo pipefail
run_real() { env -u GITHUB_PAT -u GH_TOKEN -u GITHUB_TOKEN /usr/local/bin/roborev.real "$@"; }
find_medium_trigger() {
  local path lc stripped
  while IFS= read -r path || [[ -n "${path}" ]]; do
    [[ -z "${path}" ]] && continue
    lc="${path,,}"; stripped="${lc//author/}"
    case "${lc}" in
      schema.sql|*/schema.sql|mcp/infisical-mcp/*|.github/*|k8s/*|*webhook*|services/egress-proxy/*|pkg/sanitizer/*|services/github-runner/*|nixos/*|scripts/aerial-pr.sh|ssh/*)
        printf 'sensitive path (%s)\n' "${path}"; return 0 ;;
    esac
    [[ "${stripped}" == *auth* ]] && { printf '*auth* (%s)\n' "${path}"; return 0; }
  done
  return 1
}
has_test_files() {
  local path
  while IFS= read -r path || [[ -n "${path}" ]]; do
    case "${path,,}" in
      *_test.go|*_test.sh|*.test.js|*.test.cjs|*.test.mjs|*.test.ts|*.test.tsx|*.spec.js|*.spec.ts|*.spec.tsx|test_*.py|*/test_*.py|*_test.py|tests/*|*/tests/*|*_test.rs|*test.kt|*test.java|*/src/test/*|*/src/androidtest/*) return 0 ;;
    esac
  done
  return 1
}
select_panel() {
  local input base="ci"
  input=$(cat)
  [[ -z "${input//[[:space:]]/}" ]] && { printf 'ci\n'; return 0; }
  find_medium_trigger <<<"${input}" >/dev/null && base="ci-medium"
  has_test_files <<<"${input}" || base="${base}-no-tests"
  printf '%s\n' "${base}"
}
main() {
  unset OPENAI_API_KEY || true
  if [[ "${1:-}" == "ci" && "${2:-}" == "review" ]]; then
    shift 2
    min_sev="" panel=""
    while [[ $# -gt 0 ]]; do
      case "$1" in
        --min-severity) min_sev="${2:-}"; shift 2 ;;
        --min-severity=*) min_sev="${1#*=}"; shift ;;
        --panel) panel="${2:-}"; shift 2 ;;
        --panel=*) panel="${1#*=}"; shift ;;
        *) shift ;;
      esac
    done
    branch="${GITHUB_HEAD_REF:-}" base_ref="${GITHUB_BASE_REF:-}" base_sha="" head_sha=""
    if [[ -n "${GITHUB_EVENT_PATH:-}" && -f "${GITHUB_EVENT_PATH}" ]]; then
      base_sha=$(jq -r '.pull_request.base.sha // empty' "${GITHUB_EVENT_PATH}" 2>/dev/null || true)
      head_sha=$(jq -r '.pull_request.head.sha // empty' "${GITHUB_EVENT_PATH}" 2>/dev/null || true)
    fi
    [ -n "${base_ref}" ] && r_sha=$(git rev-parse --verify -q "origin/${base_ref}" 2>/dev/null || true) && [ -n "${r_sha}" ] && base_sha="${r_sha}"
    head_sha="${head_sha:-$(git rev-parse HEAD 2>/dev/null || true)}"
    branch="${branch:-$(git rev-parse --abbrev-ref HEAD 2>/dev/null || true)}"
    [ "${branch}" = "HEAD" ] && branch=""
    [ -n "${branch}" ] && [ -n "${head_sha}" ] && git update-ref "refs/heads/${branch}" "${head_sha}" 2>/dev/null || true
    if [[ -n "${panel}" ]]; then
      echo "roborev-wrapper: using explicit panel '${panel}'" >&2
    else
      changed_files=""
      [[ -n "${base_sha}" && -n "${head_sha}" ]] && changed_files=$(git diff --name-only --no-renames "${base_sha}...${head_sha}" 2>/dev/null || true)
      panel=$(select_panel <<<"${changed_files}")
      reason="no changed files or missing base/head SHA"
      if [[ -n "${changed_files}" ]]; then
        trigger_reason=$(find_medium_trigger <<<"${changed_files}" || true)
        reason="${trigger_reason:+matched ${trigger_reason}}"
        reason="${reason:-no sensitive paths matched}"
        [[ "${panel}" == *-no-tests ]] && reason="${reason}; no test files changed"
      fi
      echo "roborev-wrapper: selected panel '${panel}' (${reason})" >&2
    fi
    ROBOREV_SYNC_BRANCH="${branch:-__none__}" run_real daemon start >/dev/null 2>&1 || true
    if [ -s "/home/ubuntu/.roborev/postgres-password" ]; then
      for _ in $(seq 1 10); do ROBOREV_SYNC_BRANCH="${branch:-__none__}" run_real sync now >/dev/null 2>&1 && break || sleep 1; done
    fi
    args=(review --wait --panel "${panel}")
    [ -n "${branch}" ] && [ -n "${base_sha}" ] && args+=(--branch="${branch}" --base="${base_sha}")
    [ -n "${min_sev}" ] && args+=(--min-severity "${min_sev}")
    raw=$(mktemp) body=$(mktemp)
    trap 'rm -f "${raw}" "${body}"' EXIT
    set +e; run_real "${args[@]}" > "${raw}" 2>&1; rc=$?
    [ -s "/home/ubuntu/.roborev/postgres-password" ] && run_real sync now >/dev/null 2>&1 || true
    set -e
    if grep -q "^Review (by " "${raw}"; then
      awk 'found{print}/^------------------------------------------------------------$/{if(!found){found=1;next}}' "${raw}" > "${body}"
      short="${head_sha:0:7}"
      short="${short:-$(git rev-parse --short=7 HEAD 2>/dev/null || echo unknown)}"
      [ "$rc" -eq 0 ] && [ -s "${body}" ] && echo "## roborev: Review Passed (\`${short}\`)" || echo "## roborev: Review Complete (\`${short}\`)"
      echo ""
      cat "${body}"
    else
      cat "${raw}"
    fi
    exit "$rc"
  fi
  exec env -u GITHUB_PAT -u GH_TOKEN -u GITHUB_TOKEN /usr/local/bin/roborev.real "$@"
}
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then main "$@"; fi
