#!/usr/bin/env bash
set -euo pipefail
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"; SCRIPT="${DIR}/aerial-pr.sh"
TMPD="$(mktemp -d)"; trap 'rm -rf "$TMPD"' EXIT
export TMPD AERIAL_SCRATCH_BASE_DIR="$TMPD/scratch" AERIAL_USE_LOOPBACK_GITHUB=1 PATH="$TMPD/bin:$PATH" AERIAL_NO_VANADIS_CHUNK=1
unset VANADIS_CHUNK_ID AERIAL_VANADIS_CHUNK_ID || true
mkdir -p "$TMPD/bin" "$TMPD/repo" "$AERIAL_SCRATCH_BASE_DIR"
git -C "$TMPD/repo" init -b main -q && git -C "$TMPD/repo" config user.email "t@e.com" && git -C "$TMPD/repo" config user.name "T"
touch "$TMPD/repo/f" && git -C "$TMPD/repo" add f && git -C "$TMPD/repo" commit -m "init" -q
git init --bare "$TMPD/origin.git" -q && git -C "$TMPD/repo" remote add origin "$TMPD/origin.git" && git -C "$TMPD/repo" push -u origin main -q
export AERIAL_REPO_URL_OVERRIDE="file://$TMPD/origin.git"
cat << 'CURL_EOF' > "$TMPD/bin/curl"
#!/usr/bin/env bash
url=""; for a in "$@"; do [[ "$a" =~ http ]] && url="$a"; done
[[ "$url" =~ /healthz ]] && { printf "\n200"; exit 0; }
[[ "$url" =~ /pulls\?state=open ]] && { echo '[]'; printf "\n200"; exit 0; }
if [[ "$url" =~ /pulls ]] && [[ "$*" =~ POST ]]; then
  echo "$*" > "$TMPD/last_post_body"; echo '{"number":99,"html_url":"https://github.com/a/b/pull/99"}'; printf "\n201"; exit 0
fi
printf "[]\n200"
CURL_EOF
chmod +x "$TMPD/bin/curl"
assert() { "$@" || { echo "ASSERT FAILED: $*" >&2; exit 1; }; }
assert_fail() { ! "$@" 2>/dev/null || { echo "EXPECTED FAILURE: $*" >&2; exit 1; }; }

# 1. Stale scratch cleanup
mkdir -p "$TMPD/scratch/stale-scratch.old"
touch -d "2 days ago" "$TMPD/scratch/stale-scratch.old"
"$SCRIPT" init --repo aerial >/dev/null
assert [ ! -d "$TMPD/scratch/stale-scratch.old" ]

# 2. Rule file size rejection (>23040 bytes)
s_rf=$("$SCRIPT" init --repo aerial | jq -r .scratch_dir)
head -c 24000 /dev/zero | tr '\0' 'A' > "$s_rf/GEMINI.md"
echo "desc" > "$s_rf/PR_DESCRIPTION.md"
assert_fail "$SCRIPT" submit "$s_rf" "feat: oversized rule file"
rm -f "$s_rf/GEMINI.md"

# 3. Missing --body-file rejection
assert_fail "$SCRIPT" submit "$s_rf" "feat: missing body" --body-file "$TMPD/nonexistent"

# 4. Long body truncation (>60000 bytes)
python3 -c "print('A'*60005)" > "$TMPD/long_body.txt"
echo "long work" > "$s_rf/long.txt"
assert "$SCRIPT" submit "$s_rf" "feat: trunc" --body-file "$TMPD/long_body.txt"
assert grep -q "Aerial Notice" "$TMPD/last_post_body"

# 5. Diverged branch rejection
br="feat/test-diverged"
git -C "$TMPD/repo" checkout -b "$br" -q && git -C "$TMPD/repo" push -u origin "$br" -q
s_div1=$("$SCRIPT" init --repo aerial --branch "$br" | jq -r .scratch_dir)
echo "l1" > "$s_div1/l1.txt"; echo "d" > "$s_div1/PR_DESCRIPTION.md"
"$SCRIPT" submit "$s_div1" "feat: first" >/dev/null
s_div2=$("$SCRIPT" init --repo aerial --branch "$br" | jq -r .scratch_dir)
echo "div local" > "$s_div2/div_l.txt" && git -C "$s_div2" add div_l.txt && git -C "$s_div2" commit -m "div local" -q
git -C "$TMPD/repo" checkout "$br" -q && git -C "$TMPD/repo" fetch origin "$br" -q && git -C "$TMPD/repo" reset --hard "origin/$br" -q
echo "div rem" > "$TMPD/repo/div_r.txt" && git -C "$TMPD/repo" add div_r.txt && git -C "$TMPD/repo" commit -m "div rem" -q && git -C "$TMPD/repo" push origin "$br" -q
echo "desc" > "$s_div2/PR_DESCRIPTION.md"
assert_fail "$SCRIPT" submit "$s_div2" "feat: submit diverged"
rm -rf "$s_div2"

# 6. Verify failure after merge preserves local branch HEAD
s_mrg=$("$SCRIPT" init --repo aerial | jq -r .scratch_dir)
mkdir -p "$s_mrg/scripts"; printf '#!/bin/sh\nexit 1\n' > "$s_mrg/scripts/verify.sh"; chmod +x "$s_mrg/scripts/verify.sh"
git -C "$s_mrg" add scripts/verify.sh && git -C "$s_mrg" commit -m "failing verify" -q
pre_head=$(git -C "$s_mrg" rev-parse HEAD)
git -C "$TMPD/repo" checkout main -q && echo "main adv" > "$TMPD/repo/m.txt" && git -C "$TMPD/repo" add m.txt && git -C "$TMPD/repo" commit -m "main adv" -q && git -C "$TMPD/repo" push origin main -q
echo "desc" > "$s_mrg/PR_DESCRIPTION.md"
assert_fail "$SCRIPT" submit "$s_mrg" "feat: fail verify after merge"
assert [ "$(git -C "$s_mrg" rev-parse HEAD)" = "$pre_head" ]

# 7. Target ID format in standalone branch
br_target=$(AERIAL_TARGET_ID=1574989632892829757 "$SCRIPT" init --repo aerial | jq -r .branch)
[[ "$br_target" =~ ^feat/aerial-pr-[0-9]{14}-t1574989632892829757-[0-9a-f]{6}$ ]] || { echo "ASSERT FAILED: br_target format $br_target" >&2; exit 1; }
# 8. Reused unpushed Vanadis scratch auto-rebases onto advanced origin/main while preserving local work
s_v1=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-rebase-ok | jq -r .scratch_dir)
echo "local commit content" > "$s_v1/local_committed.txt" && git -C "$s_v1" add local_committed.txt && git -C "$s_v1" commit -m "local work" -q; echo "dirty tracked edit" >> "$s_v1/local_committed.txt"; echo "untracked content" > "$s_v1/untracked.txt"
git -C "$TMPD/repo" checkout main -q && echo "upstream change" > "$TMPD/repo/upstream_ok.txt" && git -C "$TMPD/repo" add upstream_ok.txt && git -C "$TMPD/repo" commit -m "upstream ok" -q && git -C "$TMPD/repo" push origin main -q
up_sha=$(git -C "$TMPD/repo" rev-parse HEAD); out_v1=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-rebase-ok)
assert [ "$(echo "$out_v1" | jq -r .reused)" = "true" ]; assert git -C "$s_v1" merge-base --is-ancestor "$up_sha" HEAD; assert [ "$(git -C "$s_v1" rev-list --parents -n 1 HEAD | wc -w)" -eq 2 ]; assert [ -f "$s_v1/upstream_ok.txt" ]; assert grep -q "local commit content" "$s_v1/local_committed.txt"; assert grep -q "dirty tracked edit" "$s_v1/local_committed.txt"; assert [ "$(cat "$s_v1/untracked.txt")" = "untracked content" ]
# 9. Reused unpushed Vanadis scratch aborts cleanly on rebase conflict and preserves all local work
s_v2=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-rebase-conflict | jq -r .scratch_dir)
echo "local conflict" > "$s_v2/f" && git -C "$s_v2" add f && git -C "$s_v2" commit -m "local conflict commit" -q; v2_head=$(git -C "$s_v2" rev-parse HEAD); echo "dirty uncommitted" > "$s_v2/local_dirty.txt" && git -C "$s_v2" add local_dirty.txt
git -C "$TMPD/repo" checkout main -q && echo "remote conflict" > "$TMPD/repo/f" && git -C "$TMPD/repo" add f && git -C "$TMPD/repo" commit -m "remote conflict commit" -q && git -C "$TMPD/repo" push origin main -q
out_v2=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-rebase-conflict 2>"$TMPD/v2_err.log")
assert [ "$(echo "$out_v2" | jq -r .reused)" = "true" ]; assert grep -q "WARN: rebase" "$TMPD/v2_err.log"; assert [ ! -d "$s_v2/.git/rebase-merge" ]; assert [ ! -d "$s_v2/.git/rebase-apply" ]; assert [ "$(git -C "$s_v2" rev-parse HEAD)" = "$v2_head" ]; assert [ "$(cat "$s_v2/f")" = "local conflict" ]; assert [ "$(cat "$s_v2/local_dirty.txt")" = "dirty uncommitted" ]
# 10. Reused already-pushed Vanadis branch fast-forwards when clean and behind, and skips when dirty
out_v3_init=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-pushed-ff); s_v3=$(echo "$out_v3_init" | jq -r .scratch_dir); b_v3=$(echo "$out_v3_init" | jq -r .branch)
echo "v3 base" > "$s_v3/v3.txt" && git -C "$s_v3" add v3.txt && git -C "$s_v3" commit -m "v3 base" -q && git -C "$s_v3" push -u origin "$b_v3" -q
git -C "$TMPD/repo" checkout main -q && echo "main later" > "$TMPD/repo/main_later.txt" && git -C "$TMPD/repo" add main_later.txt && git -C "$TMPD/repo" commit -m "main later" -q && git -C "$TMPD/repo" push origin main -q; main_later_sha=$(git -C "$TMPD/repo" rev-parse HEAD)
git -C "$TMPD/repo" fetch origin "$b_v3" -q && git -C "$TMPD/repo" checkout -B "$b_v3" "origin/$b_v3" -q && echo "remote ff 1" > "$TMPD/repo/v3_rem1.txt" && git -C "$TMPD/repo" add v3_rem1.txt && git -C "$TMPD/repo" commit -m "remote ff 1" -q && git -C "$TMPD/repo" push origin "$b_v3" -q; ff1_sha=$(git -C "$TMPD/repo" rev-parse HEAD)
out_v3_ff=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-pushed-ff); assert [ "$(echo "$out_v3_ff" | jq -r .reused)" = "true" ]; assert [ "$(git -C "$s_v3" rev-parse HEAD)" = "$ff1_sha" ]; assert_fail git -C "$s_v3" merge-base --is-ancestor "$main_later_sha" HEAD
echo "dirty local" >> "$s_v3/v3.txt"; echo "remote ff 2" > "$TMPD/repo/v3_rem2.txt" && git -C "$TMPD/repo" add v3_rem2.txt && git -C "$TMPD/repo" commit -m "remote ff 2" -q && git -C "$TMPD/repo" push origin "$b_v3" -q
out_v3_dirty=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-pushed-ff 2>"$TMPD/v3_err.log"); assert [ "$(echo "$out_v3_dirty" | jq -r .reused)" = "true" ]; assert grep -q "WARN: reused branch" "$TMPD/v3_err.log"; assert [ "$(git -C "$s_v3" rev-parse HEAD)" = "$ff1_sha" ]; assert grep -q "dirty local" "$s_v3/v3.txt"
# 11. Detached HEAD local commit preserved; untracked collision falls back to HEAD; autostash conflict rolls back cleanly
s_v4=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-detached | jq -r .scratch_dir); git -C "$s_v4" checkout --detach -q && echo "det" > "$s_v4/det.txt" && git -C "$s_v4" add det.txt && git -C "$s_v4" commit -m "det" -q; det_sha=$(git -C "$s_v4" rev-parse HEAD); AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-detached >/dev/null; assert git -C "$s_v4" merge-base --is-ancestor "$det_sha" HEAD
s_v5=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-main-col | jq -r .scratch_dir); git -C "$s_v5" checkout main -q; echo "local untracked" > "$s_v5/col.txt"; git -C "$TMPD/repo" checkout main -q && echo "up col" > "$TMPD/repo/col.txt" && git -C "$TMPD/repo" add col.txt && git -C "$TMPD/repo" commit -m "up col" -q && git -C "$TMPD/repo" push origin main -q; out_v5=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-main-col 2>"$TMPD/v5_err.log"); assert [ "$(git -C "$s_v5" symbolic-ref --short HEAD)" = "$(echo "$out_v5" | jq -r .branch)" ]; assert grep -q "WARN: checkout" "$TMPD/v5_err.log"; assert [ "$(cat "$s_v5/col.txt")" = "local untracked" ]
s_v6=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-autostash-col | jq -r .scratch_dir); v6_head=$(git -C "$s_v6" rev-parse HEAD); echo "local dirty f" > "$s_v6/f"; git -C "$TMPD/repo" checkout main -q && echo "upstream dirty f" > "$TMPD/repo/f" && git -C "$TMPD/repo" add f && git -C "$TMPD/repo" commit -m "up f" -q && git -C "$TMPD/repo" push origin main -q; out_v6=$(AERIAL_NO_VANADIS_CHUNK=0 "$SCRIPT" init --repo aerial --vanadis-chunk chunk-autostash-col 2>"$TMPD/v6_err.log"); assert [ "$(echo "$out_v6" | jq -r .reused)" = "true" ]; assert grep -q "WARN: autostash" "$TMPD/v6_err.log"; assert [ -z "$(git -C "$s_v6" ls-files -u)" ]; assert [ "$(git -C "$s_v6" rev-parse HEAD)" = "$v6_head" ]; assert [ "$(cat "$s_v6/f")" = "local dirty f" ]

echo "ok - aerial-pr edge test suite passed"
