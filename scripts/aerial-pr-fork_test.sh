#!/usr/bin/env bash
set -euo pipefail
SCRIPT="$(dirname "$0")/aerial-pr.sh"; tmp_dir=$(mktemp -d); trap 'rm -rf "$tmp_dir"' EXIT
eq() { [ "$2" = "$3" ] || { echo "FAIL $1: got=[$2] want=[$3]" >&2; exit 1; }; }; has_ref() { git -C "$1" rev-parse --verify -q "refs/heads/$2" >/dev/null; }; not() { if "$@"; then echo "FAIL expected failure: $*" >&2; exit 1; fi; }
setup() {
  local d="$1"; mkdir -p "$d/bin" "$d/repos" "$d/scratch" "$d/cfg/services/vanadis"
  printf 'github_owner: acme\n' > "$d/cfg/services/vanadis/vanadis.yaml"
  cat > "$d/bin/curl" <<'MC'
#!/usr/bin/env bash
set -euo pipefail
m="GET" u="" b=""
while [ $# -gt 0 ]; do case "$1" in -X) m="$2"; shift 2;; -d) b="$2"; shift 2;; -H|-w|-m|--connect-timeout) shift 2;; -s|-f|-L) shift;; *) u="$1"; shift;; esac; done
printf '%s %s %s\n' "$m" "$u" "$(printf '%s' "$b" | tr '\n' ' ')" >> "$MOCK_CURL_LOG"
case "$m $u" in
  "POST http://proxy.test/internal/github-fork") printf '%s\n%s' "${MOCK_FORK_BODY:-{\"status\":\"created\",\"fork_owner\":\"bot-fork\"}}" "${MOCK_FORK_CODE:-202}" ;;
  "POST http://proxy.test/internal/github-fork-pr") printf '%s\n%s' "${MOCK_FORK_PR_BODY:-{\"number\":77,\"html_url\":\"https://github.com/upstream/cool-lib/pull/77\"}}" "${MOCK_FORK_PR_CODE:-201}" ;;
  "POST http://proxy.test/internal/github-api/repos/"*"/pulls") printf '%s\n%s' "${MOCK_PR_BODY:-{\"number\":42,\"html_url\":\"https://github.com/acme/demo/pull/42\"}}" "${MOCK_PR_CODE:-201}" ;;
  "GET http://proxy.test/internal/github-api/repos/"*"/pulls?state=open&head="*) printf '%s\n200' "${MOCK_EXISTING_PR:-[]}" ;;
  *) printf '{"error":"unexpected %s %s"}\n500' "$m" "$u" ;;
esac
MC
  chmod +x "$d/bin/curl"
}
bare_repo() {
  local bare="$1" work="$2"; git init -q --bare -b main "$bare"; git init -q -b main "$work"
  git -C "$work" config user.name Test; git -C "$work" config user.email test@example.com
  printf 'hello\n' > "$work/README.md"; git -C "$work" add README.md; git -C "$work" commit -q -m init
  git -C "$work" remote add origin "$bare"; git -C "$work" push -q -u origin main
}
run_pr() {
  local d="$1"; shift
  PATH="$d/bin:$PATH" MOCK_CURL_LOG="$d/curl.log" AERIAL_EGRESS_PROXY_URL="http://proxy.test" \
    AERIAL_CONFIG_DIR="$d/cfg" AERIAL_CONFIG_PATH="$d/missing.yaml" AERIAL_SCRATCH_BASE_DIR="$d/scratch" \
    AERIAL_NO_VANADIS_CHUNK=1 AERIAL_REPO_OWNER="" GIT_CONFIG_COUNT=1 \
    GIT_CONFIG_KEY_0="url.file://$d/repos/.insteadOf" GIT_CONFIG_VALUE_0="http://proxy.test/internal/github-git/" \
    bash "$SCRIPT" "$@"
}
prep_case() {
  local d="$1" up_o="$2" repo="$3" fk_o="${4:-}"; setup "$d"; mkdir -p "$d/repos/$up_o"; bare_repo "$d/repos/$up_o/$repo.git" "$d/seed"
  [ -n "$fk_o" ] && { mkdir -p "$d/repos/$fk_o"; git clone -q --bare "$d/repos/$up_o/$repo.git" "$d/repos/$fk_o/$repo.git"; }
  out=$(run_pr "$d" init "$up_o/$repo"); sd=$(echo "$out" | jq -r .scratch_dir); br=$(echo "$out" | jq -r .branch)
}
# 1. init owner/repo clones third-party repo via proxy URL.
t="$tmp_dir/t1"; prep_case "$t" upstream cool-lib
eq "t1 repo" "$(echo "$out" | jq -r .repo)" "cool-lib"
eq "t1 origin" "$(git -C "$sd" remote get-url origin)" "http://proxy.test/internal/github-git/upstream/cool-lib.git"
# 2. Same-repo submit stays unchanged and never calls fork endpoints.
t="$tmp_dir/t2"; prep_case "$t" acme demo
printf 'x\n' >> "$sd/README.md"; printf 'Body\n' > "$sd/PR_DESCRIPTION.md"
sub=$(run_pr "$t" submit "$sd" "feat(demo): update")
eq "t2 status" "$(echo "$sub" | jq -r .status)" "submitted"; eq "t2 pr" "$(echo "$sub" | jq -r .pr_number)" "42"
eq "t2 repo" "$(echo "$sub" | jq -r .repo)" "demo"; eq "t2 turn" "$(echo "$sub" | jq -r .turn_action)" "end_turn"
has_ref "$t/repos/acme/demo.git" "$br" || { echo "FAIL t2 push" >&2; exit 1; }
grep -Fq "POST http://proxy.test/internal/github-api/repos/acme/demo/pulls " "$t/curl.log"
not grep -Fq "/internal/github-fork" "$t/curl.log"
# 3. Cross-repo fork submit creates fork, pushes to returned fork_owner, opens fork PR, never pushes upstream.
t="$tmp_dir/t3"; prep_case "$t" upstream cool-lib bot-fork; enc_br=$(jq -rn --arg b "$br" '$b|@uri')
printf 'fix\n' >> "$sd/README.md"; printf 'Fork body\n' > "$sd/PR_DESCRIPTION.md"
sub=$(run_pr "$t" submit "$sd" "fix: upstream bug")
eq "t3 status" "$(echo "$sub" | jq -r .status)" "submitted"; eq "t3 pr" "$(echo "$sub" | jq -r .pr_number)" "77"
eq "t3 url" "$(echo "$sub" | jq -r .pr_url)" "https://github.com/upstream/cool-lib/pull/77"
eq "t3 repo" "$(echo "$sub" | jq -r .repo)" "cool-lib"; eq "t3 async" "$(echo "$sub" | jq -r .async)" "true"
eq "t3 turn" "$(echo "$sub" | jq -r .turn_action)" "end_turn"; [ -n "$(echo "$sub" | jq -r .commit_sha)" ]
not has_ref "$t/repos/upstream/cool-lib.git" "$br"
has_ref "$t/repos/bot-fork/cool-lib.git" "$br" || { echo "FAIL t3 fork push" >&2; exit 1; }
fk_req=$(awk '/^POST http:\/\/proxy\.test\/internal\/github-fork /{sub(/^[^ ]+ [^ ]+ /,""); print}' "$t/curl.log")
eq "t3 fk owner" "$(echo "$fk_req" | jq -r .owner)" "upstream"; eq "t3 fk repo" "$(echo "$fk_req" | jq -r .repo)" "cool-lib"
grep -Fq "GET http://proxy.test/internal/github-api/repos/upstream/cool-lib/pulls?state=open&head=bot-fork:$enc_br " "$t/curl.log"
pr_req=$(awk '/^POST http:\/\/proxy\.test\/internal\/github-fork-pr /{sub(/^[^ ]+ [^ ]+ /,""); print}' "$t/curl.log")
eq "t3 pr owner" "$(echo "$pr_req" | jq -r .owner)" "upstream"; eq "t3 pr repo" "$(echo "$pr_req" | jq -r .repo)" "cool-lib"
eq "t3 pr head" "$(echo "$pr_req" | jq -r .head_branch)" "$br"; eq "t3 pr base" "$(echo "$pr_req" | jq -r .base)" "main"
eq "t3 pr title" "$(echo "$pr_req" | jq -r .title)" "fix: upstream bug"; eq "t3 pr body" "$(echo "$pr_req" | jq -r .body)" "Fork body"
not grep -Fq "/internal/github-api/repos/upstream/cool-lib/pulls " "$t/curl.log"
# 4. Omitted fork_owner falls back to FORK_OWNER even with explicit --repo.
t="$tmp_dir/t4"; prep_case "$t" upstream cool-lib acme
printf 'fb\n' >> "$sd/README.md"; printf 'FB\n' > "$sd/PR_DESCRIPTION.md"
sub=$(MOCK_FORK_BODY='{"status":"exists"}' run_pr "$t" submit --repo upstream/cool-lib "$sd" "fix: fb")
eq "t4 status" "$(echo "$sub" | jq -r .status)" "submitted"
has_ref "$t/repos/acme/cool-lib.git" "$br" || { echo "FAIL t4 fallback push" >&2; exit 1; }
# 5. Existing open fork PR skips /internal/github-fork-pr.
t="$tmp_dir/t5"; prep_case "$t" upstream cool-lib bot-fork
printf 'u\n' >> "$sd/README.md"; printf 'U\n' > "$sd/PR_DESCRIPTION.md"
sub=$(MOCK_EXISTING_PR='[{"number":88,"html_url":"https://github.com/upstream/cool-lib/pull/88","title":"e","body":"e"}]' run_pr "$t" submit "$sd" "fix: u")
eq "t5 pr" "$(echo "$sub" | jq -r .pr_number)" "88"; not grep -Fq "/internal/github-fork-pr" "$t/curl.log"
# 6. Non-2xx on /internal/github-fork aborts before push or PR creation.
t="$tmp_dir/t6"; prep_case "$t" upstream cool-lib bot-fork
printf 'b\n' >> "$sd/README.md"; printf 'B\n' > "$sd/PR_DESCRIPTION.md"
if err=$(MOCK_FORK_CODE=403 MOCK_FORK_BODY='{"error":"private repo"}' run_pr "$t" submit "$sd" "fix: b" 2>&1); then echo "FAIL t6: expected fork error" >&2; exit 1; fi
grep -Fq "HTTP 403" <<< "$err"; not has_ref "$t/repos/bot-fork/cool-lib.git" "$br"; not grep -Fq "/internal/github-fork-pr" "$t/curl.log"
# 7. Non-2xx on /internal/github-fork-pr surfaces status and body.
t="$tmp_dir/t7"; prep_case "$t" upstream cool-lib bot-fork
printf 's\n' >> "$sd/README.md"; printf 'S\n' > "$sd/PR_DESCRIPTION.md"
if err=$(MOCK_FORK_PR_CODE=403 MOCK_FORK_PR_BODY='{"error":"secret detected"}' run_pr "$t" submit "$sd" "fix: s" 2>&1); then echo "FAIL t7: expected fork-pr error" >&2; exit 1; fi
grep -Fq "HTTP 403" <<< "$err"; grep -Fq "secret detected" <<< "$err"
# 8. Case-insensitive owner match stays same-repo; 9. no_changes skips fork creation.
t="$tmp_dir/t8"; prep_case "$t" Acme demo; printf 'c\n' >> "$sd/README.md"; printf 'C\n' > "$sd/PR_DESCRIPTION.md"
eq "t8 status" "$(run_pr "$t" submit "$sd" "fix: c" | jq -r .status)" "submitted"; not grep -Fq "/internal/github-fork" "$t/curl.log"
t="$tmp_dir/t9"; prep_case "$t" upstream cool-lib; printf 'Empty\n' > "$sd/PR_DESCRIPTION.md"
eq "t9 status" "$(run_pr "$t" submit "$sd" "chore: noop" | jq -r .status)" "no_changes"
if [ -f "$t/curl.log" ] && grep -Fq "/internal/github-fork" "$t/curl.log"; then exit 1; fi
