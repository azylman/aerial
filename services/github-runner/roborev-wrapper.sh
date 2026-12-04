#!/usr/bin/env bash
set -euo pipefail
run_real() { env -u GITHUB_PAT -u GH_TOKEN -u GITHUB_TOKEN /usr/local/bin/roborev.real "$@"; }
find_medium_trigger() {
  local path lc stripped
  while IFS= read -r path || [[ -n "${path}" ]]; do
    [[ -z "${path}" ]] && continue
    lc="${path,,}"
    stripped="${lc//author/}"
    case "${lc}" in
      schema.sql|*/schema.sql) printf 'schema.sql (%s)\n' "${path}"; return 0 ;;
      mcp/infisical-mcp/*) printf 'mcp/infisical-mcp/* (%s)\n' "${path}"; return 0 ;;
      .github/*) printf '.github/* (%s)\n' "${path}"; return 0 ;;
      k8s/*) printf 'k8s/* (%s)\n' "${path}"; return 0 ;;
      *webhook*) printf '*webhook* (%s)\n' "${path}"; return 0 ;;
    esac
    [[ "${stripped}" == *auth* ]] && { printf '*auth* (%s)\n' "${path}"; return 0; }
  done
  return 1
}
select_panel() {
  if find_medium_trigger >/dev/null; then printf 'ci-medium\n'; else printf 'ci\n'; fi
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
      [[ -n "${base_sha}" && -n "${head_sha}" ]] && changed_files=$(git diff --name-only "${base_sha}...${head_sha}" 2>/dev/null || true)
      if [[ -z "${changed_files}" ]]; then
        panel="ci"
        echo "roborev-wrapper: selected panel '${panel}' (no changed files or missing base/head SHA)" >&2
      elif trigger_reason=$(printf '%s\n' "${changed_files}" | find_medium_trigger); then
        panel=$(printf '%s\n' "${changed_files}" | select_panel)
        echo "roborev-wrapper: selected panel '${panel}' (matched ${trigger_reason})" >&2
      else
        panel=$(printf '%s\n' "${changed_files}" | select_panel)
        echo "roborev-wrapper: selected panel '${panel}' (no sensitive paths matched)" >&2
      fi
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
