#!/usr/bin/env bash
set -euo pipefail
REPO_OWNER="" FORK_OWNER="" REPO_NAME="aerial" REPO_EXP=0 OWNER_EXP=0 DEFAULT_BRANCH="main"
PROXY="${AERIAL_EGRESS_PROXY_URL:-http://egress-proxy.default.svc.cluster.local:4029}" GITHUB_API="${GITHUB_API_URL:-$PROXY/internal/github-api}"; export GIT_TERMINAL_PROMPT=0
die() { echo "ERROR: $*" >&2; exit 1; }
norm_repo() { local r="${1##*/}"; r="${r%.git}"; echo "${r:-aerial}"; }
parse_repo_spec() { local s="${1%.git}"; if [[ "$s" =~ ^([^/]+)/([^/]+)$ ]]; then REPO_OWNER="${BASH_REMATCH[1]}"; OWNER_EXP=1; REPO_NAME="$(norm_repo "${BASH_REMATCH[2]}")"; else REPO_NAME="$(norm_repo "$s")"; fi; }
resolve_owner() {
  [ "$OWNER_EXP" = "1" ] && [ -n "$REPO_OWNER" ] && return 0; [ -n "${AERIAL_REPO_OWNER:-}" ] && { REPO_OWNER="$AERIAL_REPO_OWNER"; return 0; }
  local cfg_dir="${AERIAL_CONFIG_DIR:-/share/aerial-config}" o="" u; [ -r "$cfg_dir/services/vanadis/vanadis.yaml" ] && o=$(sed -n 's/^[[:space:]]*github_owner:[[:space:]]*\([^#[:space:]]*\).*/\1/p' "$cfg_dir/services/vanadis/vanadis.yaml" | head -n 1 | tr -d "\"'") || o=""; [ -n "$o" ] && [ "$o" != "your-github-username" ] && { REPO_OWNER="$o"; return 0; }
  u=$(git -c safe.directory='*' -C "$cfg_dir" remote get-url origin 2>/dev/null || true); u="${u%.git}"; [[ "$u" =~ (github\.com|/internal/github-git)[:/]([^/]+)/([^/]+)$ ]] && REPO_OWNER="${BASH_REMATCH[2]}" || REPO_OWNER="azylman"
}
resolve_local_owner() { local so="$REPO_OWNER" se="$OWNER_EXP"; OWNER_EXP=0; REPO_OWNER=""; resolve_owner; FORK_OWNER="$REPO_OWNER"; REPO_OWNER="$so"; OWNER_EXP="$se"; }; to_lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }
resolve_config_repo() { [ "$OWNER_EXP" = "0" ] && [ "$REPO_NAME" = "aerial-config" ] || return 0; local cfg_dir="${AERIAL_CONFIG_DIR:-/share/aerial-config}" u; u=$(git -c safe.directory='*' -C "$cfg_dir" remote get-url origin 2>/dev/null || true); u="${u%.git}"; [[ "$u" =~ (github\.com|/internal/github-git)[:/]([^/]+)/([^/]+)$ ]] && REPO_NAME="$(norm_repo "${BASH_REMATCH[3]}")" || true; }
resolve_author_email() { [ -n "${AERIAL_GIT_AUTHOR_EMAIL:-}" ] && { echo "$AERIAL_GIT_AUTHOR_EMAIL"; return 0; }; local f="${AERIAL_CONFIG_PATH:-/share/aerial-config/config.yaml}" e=""; [ -r "$f" ] && e=$(sed -n 's/^[[:space:]]*git_author_email:[[:space:]]*\([^#[:space:]]*\).*/\1/p' "$f" | head -n 1 | tr -d "\"'") || e=""; echo "${e:-aerial@noreply.github.com}"; }
parse_remote() { local u; u=$(git config --get remote.origin.url 2>/dev/null || true); u="${u%.git}"; if [[ "$u" =~ (github\.com|/internal/github-git)[:/]([^/]+)/([^/]+)$ ]]; then [ "$OWNER_EXP" = "0" ] && REPO_OWNER="${BASH_REMATCH[2]}" || true; [ "$REPO_EXP" = "0" ] && REPO_NAME="$(norm_repo "${BASH_REMATCH[3]}")" || true; fi; }
gh_call() { curl -s --connect-timeout 3 -m 15 -w "\n%{http_code}" -H "Accept: application/vnd.github.v3+json" "$@"; }
get_v() { if [ "$1" = "$2" ]; then [ "$3" -ge 2 ] || die "$1 requires value"; echo "$4"; else echo "${1#*=}"; fi; }
is_ok() { [[ "${1:-}" =~ ^[0-9]+$ ]] && [ "$1" -ge 200 ] && [ "$1" -lt 300 ]; }
find_open_pr() { gh_call -X GET "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/pulls?state=open&head=$1:$enc_b" | sed '$d' | jq -c '.[0] // empty' 2>/dev/null || true; }
CMD="" OPT_BR="" OPT_BFILE="" ARGS=() CHUNK="${AERIAL_VANADIS_CHUNK_ID:-}"; [ "${AERIAL_NO_VANADIS_CHUNK:-0}" = "1" ] && CHUNK=""
while [ $# -gt 0 ]; do
  case "$1" in
    init|submit|override-roborev) [ -z "$CMD" ] && CMD="$1" || ARGS+=("$1"); shift ;;
    --repo|-r|--repo=*) REPO_EXP=1; parse_repo_spec "$(get_v "$1" "${1%%=*}" $# "${2:-}")"; [ "$1" = "${1%%=*}" ] && shift 2 || shift ;;
    --branch|--branch=*) OPT_BR="$(get_v "$1" "${1%%=*}" $# "${2:-}")"; [ "$1" = "${1%%=*}" ] && shift 2 || shift ;;
    --body-file|--body-file=*) OPT_BFILE="$(get_v "$1" "${1%%=*}" $# "${2:-}")"; [ "$1" = "${1%%=*}" ] && shift 2 || shift ;;
    --vanadis-chunk|--vanadis-chunk=*) CHUNK="$(get_v "$1" "${1%%=*}" $# "${2:-}")"; [ "$1" = "${1%%=*}" ] && shift 2 || shift ;;
    -*) die "$1 not supported" ;;
    *) ARGS+=("$1"); shift ;;
  esac
done
if [ "$CMD" = "init" ]; then
  [ -n "$OPT_BFILE" ] && die "--body-file only for submit"
  BR="$OPT_BR"; [ -n "${ARGS[0]:-}" ] && [ "$REPO_EXP" = "0" ] && parse_repo_spec "${ARGS[0]}"; resolve_owner; resolve_config_repo
  r_url="${AERIAL_REPO_URL_OVERRIDE:-$PROXY/internal/github-git/${REPO_OWNER}/${REPO_NAME}.git}"
  base="${AERIAL_SCRATCH_BASE_DIR:-/data/scratch}"; [ ! -w "$base" ] && base="${TMPDIR:-/tmp}"; mkdir -p "$base"
  find "$base" -maxdepth 1 -type d -name '*-scratch.*' -mmin +1440 -exec rm -rf {} + 2>/dev/null || true
  tid="${AERIAL_TARGET_ID:-}"; [[ ! "$tid" =~ ^[0-9]{17,20}$ ]] && tid=""; rnd=$(head -c 8 /dev/urandom | md5sum | head -c 6); s_dir=""; b_name="$BR"
  [ -z "$b_name" ] && [ -n "$CHUNK" ] && { sc="$(printf '%s' "$CHUNK" | sed 's/[^a-zA-Z0-9_-]/_/g')"; s_dir="${base}/vanadis-${sc}-${REPO_NAME}"; b_name="feat/${REPO_NAME}-pr-vanadis-${sc}${tid:+-t$tid}-${rnd}"; }
  [ -z "$b_name" ] && b_name="feat/${REPO_NAME}-pr-$(date +%Y%m%d%H%M%S)${tid:+-t$tid}-${rnd}"
  if [ -n "$s_dir" ] && [ -d "$s_dir/.git" ] && git -C "$s_dir" rev-parse --verify HEAD >/dev/null 2>&1; then
    ex_b="$(git -C "$s_dir" symbolic-ref --short HEAD 2>/dev/null || true)"; [ -n "$ex_b" ] && [ "$ex_b" != "HEAD" ] && [ "$ex_b" != "$DEFAULT_BRANCH" ] && { jq -n --arg s initialized --arg sd "$s_dir" --arg b "$ex_b" --arg r "$REPO_NAME" --argjson u true '{status:$s,scratch_dir:$sd,branch:$b,repo:$r,reused:$u}'; exit 0; }
  fi
  [ -n "$s_dir" ] && rm -rf "$s_dir" || s_dir=$(mktemp -d "${base}/${REPO_NAME}-scratch.XXXXXX")
  git clone --depth 20 --single-branch -b "${BR:-$DEFAULT_BRANCH}" "$r_url" "$s_dir" >&2 || { rm -rf "$s_dir"; die "clone failed"; }
  chmod 700 "$s_dir"; git -C "$s_dir" config user.name "Aerial"; git -C "$s_dir" config user.email "$(resolve_author_email)"
  if [ -z "$BR" ]; then git -C "$s_dir" checkout -b "$b_name" >/dev/null 2>&1; elif [ "$BR" != "$DEFAULT_BRANCH" ]; then git -C "$s_dir" fetch --depth 20 origin "$DEFAULT_BRANCH" >/dev/null 2>&1 || true; fi
  jq -n --arg s initialized --arg sd "$s_dir" --arg b "$b_name" --arg r "$REPO_NAME" '{status:$s,scratch_dir:$sd,branch:$b,repo:$r}'
elif [ "$CMD" = "submit" ]; then
  [ -n "$OPT_BR" ] && die "--branch only for init"
  BODY="" BFILE="$OPT_BFILE" s_dir="${ARGS[0]:-}" msg="${ARGS[1]:-}"; [ -d "$s_dir" ] || die "valid scratch dir required"
  if [ -n "$BFILE" ]; then r_file="$BFILE"; [ ! -f "$r_file" ] && [ -f "$s_dir/$r_file" ] && r_file="$s_dir/$r_file"; [ -r "$r_file" ] || die "body file not found: $BFILE"; BODY="$(cat "$r_file")"
  elif [ -s "$s_dir/PR_DESCRIPTION.md" ]; then BODY="$(cat "$s_dir/PR_DESCRIPTION.md")"; fi
  trap 'if [ $? -eq 0 ]; then [ -f "$s_dir/MODULE.bazel" ] && command -v bazel >/dev/null 2>&1 && (cd "$s_dir" && bazel shutdown >/dev/null 2>&1 || true); rm -rf "$s_dir"; fi' EXIT INT TERM
  cd "$s_dir"; git config user.name "Aerial"; git config user.email "$(resolve_author_email)"; resolve_local_owner; resolve_owner; parse_remote
  is_fork=0; [ -n "$FORK_OWNER" ] && [ -n "$REPO_OWNER" ] && [ "$(to_lower "$REPO_OWNER")" != "$(to_lower "$FORK_OWNER")" ] && is_fork=1
  cur_b=$(git rev-parse --abbrev-ref HEAD); enc_b=$(jq -rn --arg b "$cur_b" '$b|@uri'); ex_pr="" b_from_ex=0
  [ -n "$cur_b" ] && [ "$cur_b" != "$DEFAULT_BRANCH" ] && { [ "$is_fork" = "0" ] && ex_pr=$(find_open_pr "$REPO_OWNER") || { [ -z "${BODY//[[:space:]]/}" ] && ex_pr=$(find_open_pr "$FORK_OWNER") || true; }; }
  [ -n "$ex_pr" ] && { [ -z "$BODY" ] && { BODY=$(echo "$ex_pr" | jq -r 'if ((.body // "") | test("\\S")) then .body else (.title // "Automated update") end'); b_from_ex=1; }; [ -z "$msg" ] && msg=$(echo "$ex_pr" | jq -r '.title // empty'); }
  [ -z "${BODY//[[:space:]]/}" ] && die "PR description mandatory"
  git add -A -- ':!PR_DESCRIPTION.md'; git rm --cached -f --ignore-unmatch PR_DESCRIPTION.md >/dev/null 2>&1 || true
  git fetch origin "+refs/heads/$DEFAULT_BRANCH:refs/remotes/origin/$DEFAULT_BRANCH" >/dev/null 2>&1 || true
  [ "$is_fork" = "0" ] && { git fetch origin "+refs/heads/$cur_b:refs/remotes/origin/$cur_b" >/dev/null 2>&1 || true; }
  t_sha=$(git rev-parse --verify -q "refs/remotes/origin/$DEFAULT_BRANCH" 2>/dev/null || echo ""); has_c=0
  [ -n "$t_sha" ] && ! git diff --quiet "$t_sha" HEAD 2>/dev/null && has_c=1; [ -z "$t_sha" ] && [ "$(git rev-parse HEAD 2>/dev/null)" != "$(git rev-parse "$DEFAULT_BRANCH" 2>/dev/null || true)" ] && has_c=1
  git diff --cached --quiet && [ "$has_c" -eq 0 ] && { jq -n --arg s no_changes --arg m "No modifications detected in scratch directory." '{status:$s,message:$m}'; exit 0; }
  if [ -f .git/.aerial-verified-tree ] && git diff --quiet 2>/dev/null && [ "$(git write-tree 2>/dev/null)" = "$(cat .git/.aerial-verified-tree 2>/dev/null)" ]; then echo "⚡ Skipping duplicate pre-flight verification (staged tree already verified)." >&2
  elif [ -f scripts/verify.sh ]; then chmod +x scripts/verify.sh && ./scripts/verify.sh --staged >&2 || die "Pre-flight verification failed"; fi
  title="${msg:-feat($REPO_NAME): automated update by Aerial}"; title=$(printf "%s\n" "$title" | awk 'NF{print;exit}' | cut -c 1-256); c_msg="$title"
  [ "$b_from_ex" = "0" ] && [[ "$msg" != *"$BODY"* ]] && c_msg=$(printf "%s\n\n%s" "$title" "$BODY"); ! git diff --cached --quiet && git commit -m "$c_msg" >/dev/null
  if [ "$is_fork" = "1" ]; then
    raw=$(gh_call -X POST -H "Content-Type: application/json" "$PROXY/internal/github-fork" -d "$(jq -n --arg o "$REPO_OWNER" --arg r "$REPO_NAME" '{owner:$o,repo:$r}')"); f_code=$(echo "$raw" | tail -n1); f_resp=$(echo "$raw" | sed '$d')
    is_ok "$f_code" || die "Failed to create/verify fork for $REPO_OWNER/$REPO_NAME (HTTP $f_code): $f_resp"
    fork_owner=$(echo "$f_resp" | jq -r '.fork_owner // empty' 2>/dev/null || true); [ -z "$fork_owner" ] && fork_owner="$FORK_OWNER"; [ -n "$fork_owner" ] || die "Failed to resolve fork owner"
    f_url="$PROXY/internal/github-git/$fork_owner/$REPO_NAME.git"; git remote get-url fork >/dev/null 2>&1 && git remote set-url fork "$f_url" || git remote add fork "$f_url"
    p_err=$(git push -u fork "$cur_b" 2>&1) || die "push to fork failed: $p_err"
    [ -n "$cur_b" ] && [ "$cur_b" != "$DEFAULT_BRANCH" ] && { [ -z "$ex_pr" ] || [ "$(to_lower "$fork_owner")" != "$(to_lower "$FORK_OWNER")" ]; } && ex_pr=$(find_open_pr "$fork_owner")
    [ -z "$ex_pr" ] && { raw=$(gh_call -X POST -H "Content-Type: application/json" "$PROXY/internal/github-fork-pr" -d "$(jq -n --arg o "$REPO_OWNER" --arg r "$REPO_NAME" --arg h "$cur_b" --arg b "$DEFAULT_BRANCH" --arg t "$title" --arg bd "$BODY" '{owner:$o,repo:$r,head_branch:$h,base:$b,title:$t,body:$bd}')"); p_code=$(echo "$raw" | tail -n1); p_resp=$(echo "$raw" | sed '$d'); is_ok "$p_code" || die "Failed to create fork Pull Request (HTTP $p_code): $p_resp"; ex_pr="$p_resp"; }
  else
    git fetch origin "+refs/heads/$DEFAULT_BRANCH:refs/remotes/origin/$DEFAULT_BRANCH" >/dev/null 2>&1 || true; p_err=$(git push -u origin "$cur_b" 2>&1) || die "push failed: $p_err"
    [ -z "$ex_pr" ] && { raw=$(gh_call -X POST "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/pulls" -d "$(jq -n --arg t "$title" --arg h "$cur_b" --arg b "$DEFAULT_BRANCH" --arg bd "$BODY" '{title:$t,head:$h,base:$b,body:$bd}')"); p_code=$(echo "$raw" | tail -n1); p_resp=$(echo "$raw" | sed '$d'); is_ok "$p_code" || die "Failed to create Pull Request (HTTP $p_code): $p_resp"; ex_pr="$p_resp"; }
  fi
  p_num=$(echo "$ex_pr" | jq -r '.number // empty'); p_url=$(echo "$ex_pr" | jq -r '.html_url // empty'); c_sha=$(git rev-parse HEAD); [ -z "$p_num" ] && die "Failed PR: $ex_pr"
  jq -n --arg s submitted --arg u "$p_url" --argjson n "$p_num" --arg b "$cur_b" --arg c "$c_sha" --arg r "$REPO_NAME" --arg m "PR #$p_num submitted on $REPO_OWNER/$REPO_NAME. Continuous delivery automated via push events. End active turn now." '{status:$s,pr_url:$u,pr_number:$n,branch:$b,commit_sha:$c,async:true,repo:$r,turn_action:"end_turn",message:$m}'
elif [ "$CMD" = "override-roborev" ]; then
  [ -n "$OPT_BR" ] && die "--branch only for init"; [ -n "$OPT_BFILE" ] && die "--body-file only for submit"
  pr="${ARGS[0]:-}" reb="${ARGS[1]:-}"; [[ "$pr" =~ ^[0-9]+$ ]] && [ -n "${reb//[[:space:]]/}" ] || die "numeric PR number and rebuttal required"
  resolve_owner; resolve_config_repo; parse_remote; raw=$(gh_call -X GET "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/pulls/$pr"); code=$(echo "$raw" | tail -n1); resp=$(echo "$raw" | sed '$d')
  is_ok "$code" || die "Query PR failed (HTTP $code)"; [ "$(echo "$resp" | jq -r .state)" = "closed" ] && die "PR #$pr is closed"; h_sha=$(echo "$resp" | jq -r '.head.sha // empty'); short_sha="${h_sha:0:7}"; pr_url=$(echo "$resp" | jq -r '.html_url // empty'); [ -n "$h_sha" ] || die "Could not resolve head SHA"
  comments=$(gh_call -X GET "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/issues/$pr/comments?per_page=100" | sed '$d')
  exists=$(echo "$comments" | jq -r --arg s "$short_sha" '[.[]? | select((.body//"") | contains("## roborev-override") and contains($s))] | first // empty')
  [ -z "$exists" ] && { raw=$(gh_call -H "Content-Type: application/json" -X POST -d "$(jq -n --arg b "$(printf '## roborev-override (`%s`)\n\n**Commit:** `%s`\n**Technical Rebuttal:**\n%s\n' "$short_sha" "$h_sha" "$reb")" '{body: $b}')" "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/issues/$pr/comments"); is_ok "$(echo "$raw" | tail -n1)" || die "Comment failed"; }
  raw=$(gh_call -X GET "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/commits/$h_sha/check-runs?per_page=100"); code=$(echo "$raw" | tail -n1); checks=$(echo "$raw" | sed '$d'); is_ok "$code" || die "Query check-runs failed (HTTP $code)"
  job_id=$(echo "$checks" | jq -r '[.check_runs[]? | select((.app.slug // "") == "github-actions" and ((.name // "") | ascii_downcase | contains("roborev")))] | sort_by((if .conclusion == "failure" then 1 else 0 end), (.id // 0)) | (last // {}) | .id // empty'); [ -n "$job_id" ] || die "No RoboRev check run found for commit $short_sha"
  raw=$(gh_call -X GET "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/actions/jobs/$job_id"); code=$(echo "$raw" | tail -n1); job=$(echo "$raw" | sed '$d'); is_ok "$code" || die "Query Actions job $job_id failed (HTTP $code)"; run_id=$(echo "$job" | jq -r '.run_id // empty'); [ -n "$run_id" ] || die "No run_id found for Actions job $job_id"
  raw=$(gh_call -X GET "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/actions/runs/$run_id"); code=$(echo "$raw" | tail -n1); run=$(echo "$raw" | sed '$d'); is_ok "$code" || die "Query workflow run $run_id failed (HTTP $code)"; run_stat=$(echo "$run" | jq -r '.status // empty')
  rerun_call() { local c; c=$(gh_call -X POST "$GITHUB_API/repos/$REPO_OWNER/$REPO_NAME/actions/runs/$run_id/$1" | tail -n1); [ "$c" = "409" ] || is_ok "$c"; }; m="Re-run skipped (workflow run status: ${run_stat:-unknown}; retry after completion if check stays red)."; [ "$run_stat" = "completed" ] && { rerun_call rerun-failed-jobs || rerun_call rerun || die "Rerun failed for workflow run $run_id"; m="Re-run triggered."; }
  jq -n --arg pr_url "$pr_url" --argjson pr_number "$pr" --arg commit_sha "$h_sha" --argjson run_id "$run_id" --arg repo "$REPO_NAME" --arg message "RoboRev gate overridden for PR #$pr ($short_sha) on $REPO_OWNER/$REPO_NAME. $m" '{status: "overridden", pr_url: $pr_url, pr_number: $pr_number, commit_sha: $commit_sha, run_id: $run_id, repo: $repo, turn_action: "end_turn", message: $message}'
else echo "Usage: $0 {init|submit|override-roborev}" >&2; exit 1; fi
