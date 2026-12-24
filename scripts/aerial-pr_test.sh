#!/usr/bin/env bash
set -euo pipefail
SCRIPT="$(dirname "$0")/aerial-pr.sh"; tmp_dir=$(mktemp -d); trap 'rm -rf "$tmp_dir"' EXIT
eq() { [ "$2" = "$3" ] || { echo "FAIL $1: got=[$2] want=[$3]" >&2; exit 1; }; }
not_ok() { if "$@"; then echo "FAIL expected failure: $*" >&2; exit 1; fi; }

# resolve_author_email tests
eval "$(grep '^resolve_author_email()' "$SCRIPT")"; eq "missing file" "$(AERIAL_GIT_AUTHOR_EMAIL="" AERIAL_CONFIG_PATH="$tmp_dir/missing.yaml" resolve_author_email)" "aerial@noreply.github.com"
printf 'model: foo\n' > "$tmp_dir/config.yaml"; eq "missing key" "$(AERIAL_GIT_AUTHOR_EMAIL="" AERIAL_CONFIG_PATH="$tmp_dir/config.yaml" resolve_author_email)" "aerial@noreply.github.com"
printf 'model: foo\ngit_author_email: "dev@example.com" # trailing comment\n' > "$tmp_dir/config.yaml"; eq "yaml value" "$(AERIAL_GIT_AUTHOR_EMAIL="" AERIAL_CONFIG_PATH="$tmp_dir/config.yaml" resolve_author_email)" "dev@example.com"
eq "env override" "$(AERIAL_GIT_AUTHOR_EMAIL="override@example.com" AERIAL_CONFIG_PATH="$tmp_dir/config.yaml" resolve_author_email)" "override@example.com"
# Repo & owner resolution tests
eval "$(grep -E '^(norm_repo|parse_repo_spec|resolve_config_repo)\(\)' "$SCRIPT")"; eval "$(sed -n '/^resolve_owner()/,/^}/p' "$SCRIPT")"
reset_repo_state() { REPO_OWNER=""; REPO_NAME="aerial"; REPO_EXP=0; OWNER_EXP=0; }; make_git_origin() { rm -rf "$1"; mkdir -p "$1"; git -C "$1" init -q; git -C "$1" remote add origin "$2"; }; cfg_dir="$tmp_dir/cfg"
make_git_origin "$cfg_dir" "https://github.com/acme/custom-cfg.git"; reset_repo_state; parse_repo_spec "aerial-config"
AERIAL_CONFIG_DIR="$cfg_dir" AERIAL_REPO_OWNER="" resolve_owner; AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
eq "https owner" "$REPO_OWNER" "acme"; eq "https repo" "$REPO_NAME" "custom-cfg"
make_git_origin "$cfg_dir" "http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/acme/aerial-e2e-123.git"; reset_repo_state; parse_repo_spec "aerial-config"
AERIAL_CONFIG_DIR="$cfg_dir" AERIAL_REPO_OWNER="" resolve_owner; AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
eq "egress owner" "$REPO_OWNER" "acme"; eq "egress repo" "$REPO_NAME" "aerial-e2e-123"
reset_repo_state; parse_repo_spec "other/aerial-config"; AERIAL_CONFIG_DIR="$cfg_dir" AERIAL_REPO_OWNER="" resolve_owner; AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
eq "explicit owner" "$REPO_OWNER" "other"; eq "explicit repo" "$REPO_NAME" "aerial-config"
reset_repo_state; parse_repo_spec "aerial"; AERIAL_CONFIG_DIR="$cfg_dir" AERIAL_REPO_OWNER="" resolve_owner; AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
eq "non-config repo" "$REPO_NAME" "aerial"
reset_repo_state; parse_repo_spec "aerial-config"; AERIAL_CONFIG_DIR="$tmp_dir/missing-cfg" resolve_config_repo
eq "missing cfg fallback" "$REPO_NAME" "aerial-config"
make_git_origin "$cfg_dir" "https://gitlab.example.com/acme/custom-cfg.git"; reset_repo_state; parse_repo_spec "aerial-config"; AERIAL_CONFIG_DIR="$cfg_dir" resolve_config_repo
eq "non-matching remote fallback" "$REPO_NAME" "aerial-config"

# override-roborev hermetic tests
setup_override() {
  local d="$1"; mkdir -p "$d/bin" "$d/cfg/services/vanadis"; printf 'github_owner: acme\n' > "$d/cfg/services/vanadis/vanadis.yaml"
  cat > "$d/bin/curl" <<'MC'
#!/usr/bin/env bash
set -euo pipefail
m="GET" u="" b=""; while [ $# -gt 0 ]; do case "$1" in -X) m="$2"; shift 2;; -d) b="$2"; shift 2;; -H|-w|-m|--connect-timeout) shift 2;; -s|-f|-L) shift;; *) u="$1"; shift;; esac; done
printf '%s %s %s\n' "$m" "$u" "$(printf '%s' "$b" | tr '\n' ' ')" >> "$MOCK_CURL_LOG"
def_pr='{"state":"open","head":{"sha":"abcdef1234567890"},"html_url":"https://github.com/acme/aerial/pull/99"}'
def_ch='{"check_runs":[]}'; def_jb='{"run_id":5001}'; def_rn='{"status":"completed"}'
case "$m $u" in
  "GET http://proxy.test/internal/github-api/repos/"*"/pulls/"*) printf '%s\n%s' "${MOCK_PR_BODY:-$def_pr}" "${MOCK_PR_CODE:-200}" ;;
  "GET http://proxy.test/internal/github-api/repos/"*"/issues/"*"/comments?per_page=100") printf '%s\n200' "${MOCK_COMMENTS_BODY:-[]}" ;;
  "POST http://proxy.test/internal/github-api/repos/"*"/issues/"*"/comments") printf '{"id":1}\n201' ;;
  "GET http://proxy.test/internal/github-api/repos/"*"/commits/"*"/check-runs?per_page=100") printf '%s\n%s' "${MOCK_CHECKS_BODY:-$def_ch}" "${MOCK_CHECKS_CODE:-200}" ;;
  "GET http://proxy.test/internal/github-api/repos/"*"/actions/jobs/"*) printf '%s\n%s' "${MOCK_JOB_BODY:-$def_jb}" "${MOCK_JOB_CODE:-200}" ;;
  "GET http://proxy.test/internal/github-api/repos/"*"/actions/runs/"*) printf '%s\n%s' "${MOCK_RUN_BODY:-$def_rn}" "${MOCK_RUN_CODE:-200}" ;;
  "POST http://proxy.test/internal/github-api/repos/"*"/actions/runs/"*"/rerun-failed-jobs") printf '{}\n%s' "${MOCK_RERUN_FAILED_CODE:-201}" ;;
  "POST http://proxy.test/internal/github-api/repos/"*"/actions/runs/"*"/rerun") printf '{}\n%s' "${MOCK_RERUN_CODE:-201}" ;;
  *) printf '{"error":"unexpected %s %s"}\n500' "$m" "$u" ;;
esac
MC
  chmod +x "$d/bin/curl"
}
run_override() {
  local d="$1"; shift
  PATH="$d/bin:$PATH" MOCK_CURL_LOG="$d/curl.log" GITHUB_API_URL="" AERIAL_EGRESS_PROXY_URL="http://proxy.test" AERIAL_CONFIG_DIR="$d/cfg" \
    AERIAL_CONFIG_PATH="$d/missing.yaml" AERIAL_NO_VANADIS_CHUNK=1 AERIAL_REPO_OWNER="" bash "$SCRIPT" override-roborev "$@"
}

# 1. Selects failed RoboRev Code Review check run over higher-id failed Desktop CI check run.
t="$tmp_dir/ov1"; setup_override "$t"
out=$(MOCK_CHECKS_BODY='{"check_runs":[{"id":999,"name":"Desktop CI","app":{"slug":"github-actions"},"conclusion":"failure"},{"id":202,"name":"RoboRev Code Review","app":{"slug":"github-actions"},"conclusion":"failure"}]}' MOCK_JOB_BODY='{"run_id":7777}' MOCK_RUN_BODY='{"status":"completed"}' run_override "$t" --repo acme/aerial 99 "False positive: invariant holds")
eq "ov1 status" "$(echo "$out" | jq -r .status)" "overridden"; eq "ov1 pr_number" "$(echo "$out" | jq -r .pr_number)" "99"
eq "ov1 pr_url" "$(echo "$out" | jq -r .pr_url)" "https://github.com/acme/aerial/pull/99"; eq "ov1 commit_sha" "$(echo "$out" | jq -r .commit_sha)" "abcdef1234567890"
eq "ov1 run_id" "$(echo "$out" | jq -r .run_id)" "7777"; eq "ov1 repo" "$(echo "$out" | jq -r .repo)" "aerial"; eq "ov1 turn_action" "$(echo "$out" | jq -r .turn_action)" "end_turn"
grep -Fq "Re-run triggered." <<< "$(echo "$out" | jq -r .message)"
grep -Fq "GET http://proxy.test/internal/github-api/repos/acme/aerial/commits/abcdef1234567890/check-runs?per_page=100" "$t/curl.log"
grep -Fq "GET http://proxy.test/internal/github-api/repos/acme/aerial/actions/jobs/202" "$t/curl.log"
grep -Fq "GET http://proxy.test/internal/github-api/repos/acme/aerial/actions/runs/7777" "$t/curl.log"
grep -Fq "POST http://proxy.test/internal/github-api/repos/acme/aerial/actions/runs/7777/rerun-failed-jobs" "$t/curl.log"

# 2. Matches lowercase roborev check run name (aerial-config); 3. Prefers failed over passing RoboRev run.
t="$tmp_dir/ov2"; setup_override "$t"
out=$(MOCK_CHECKS_BODY='{"check_runs":[{"id":303,"name":"roborev","app":{"slug":"github-actions"},"conclusion":"failure"}]}' MOCK_JOB_BODY='{"run_id":8888}' run_override "$t" --repo acme/aerial-config 12 "Verified safe")
eq "ov2 run_id" "$(echo "$out" | jq -r .run_id)" "8888"; eq "ov2 repo" "$(echo "$out" | jq -r .repo)" "aerial-config"
grep -Fq "GET http://proxy.test/internal/github-api/repos/acme/aerial-config/actions/jobs/303" "$t/curl.log"; grep -Fq "POST http://proxy.test/internal/github-api/repos/acme/aerial-config/actions/runs/8888/rerun-failed-jobs" "$t/curl.log"
t="$tmp_dir/ov3"; setup_override "$t"
out=$(MOCK_CHECKS_BODY='{"check_runs":[{"id":401,"name":"RoboRev Code Review","app":{"slug":"github-actions"},"conclusion":"failure"},{"id":499,"name":"RoboRev Code Review","app":{"slug":"github-actions"},"conclusion":"success"}]}' MOCK_JOB_BODY='{"run_id":9001}' run_override "$t" --repo acme/aerial 99 "Prefer failure")
eq "ov3 run_id" "$(echo "$out" | jq -r .run_id)" "9001"; grep -Fq "GET http://proxy.test/internal/github-api/repos/acme/aerial/actions/jobs/401" "$t/curl.log"

# 4. Fails closed when rerun-failed-jobs and rerun both return HTTP 403.
t="$tmp_dir/ov4"; setup_override "$t"
if err=$(MOCK_CHECKS_BODY='{"check_runs":[{"id":501,"name":"RoboRev Code Review","app":{"slug":"github-actions"},"conclusion":"failure"}]}' MOCK_JOB_BODY='{"run_id":9002}' MOCK_RERUN_FAILED_CODE=403 MOCK_RERUN_CODE=403 run_override "$t" --repo acme/aerial 99 "Blocked rerun" 2>&1); then echo "FAIL ov4: expected non-zero exit on 403" >&2; exit 1; fi
grep -Fq "Rerun failed" <<< "$err"; grep -Fq "POST http://proxy.test/internal/github-api/repos/acme/aerial/actions/runs/9002/rerun-failed-jobs" "$t/curl.log"; grep -Fq "POST http://proxy.test/internal/github-api/repos/acme/aerial/actions/runs/9002/rerun " "$t/curl.log"

# 5. Skips rerun (accurate message) when in_progress; succeeds on HTTP 409 without fallback.
t="$tmp_dir/ov5a"; setup_override "$t"
out=$(MOCK_CHECKS_BODY='{"check_runs":[{"id":601,"name":"RoboRev Code Review","app":{"slug":"github-actions"},"conclusion":"failure"}]}' MOCK_JOB_BODY='{"run_id":9003}' MOCK_RUN_BODY='{"status":"in_progress"}' run_override "$t" --repo acme/aerial 99 "Running")
eq "ov5a status" "$(echo "$out" | jq -r .status)" "overridden"; eq "ov5a run_id" "$(echo "$out" | jq -r .run_id)" "9003"; not_ok grep -Fq "/rerun" "$t/curl.log"
grep -Fq "Re-run skipped (workflow run status: in_progress" <<< "$(echo "$out" | jq -r .message)"; not_ok grep -Fq "Re-run triggered" <<< "$(echo "$out" | jq -r .message)"
t="$tmp_dir/ov5b"; setup_override "$t"
out=$(MOCK_CHECKS_BODY='{"check_runs":[{"id":602,"name":"RoboRev Code Review","app":{"slug":"github-actions"},"conclusion":"failure"}]}' MOCK_JOB_BODY='{"run_id":9004}' MOCK_RERUN_FAILED_CODE=409 MOCK_RERUN_CODE=403 run_override "$t" --repo acme/aerial 99 "Conflict")
eq "ov5b status" "$(echo "$out" | jq -r .status)" "overridden"; eq "ov5b run_id" "$(echo "$out" | jq -r .run_id)" "9004"; not_ok grep -Fq "POST http://proxy.test/internal/github-api/repos/acme/aerial/actions/runs/9004/rerun " "$t/curl.log"

# 6. Fails cleanly when no RoboRev check run exists on the commit.
t="$tmp_dir/ov6"; setup_override "$t"
if err=$(MOCK_CHECKS_BODY='{"check_runs":[{"id":701,"name":"Desktop CI","app":{"slug":"github-actions"},"conclusion":"success"},{"id":702,"name":"roborev","app":{"slug":"other-app"},"conclusion":"failure"}]}' run_override "$t" --repo acme/aerial 99 "Missing" 2>&1); then echo "FAIL ov6: expected non-zero exit" >&2; exit 1; fi
grep -Fq "No RoboRev check run found" <<< "$err"
