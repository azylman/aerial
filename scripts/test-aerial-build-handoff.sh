#!/usr/bin/env bash
set -euo pipefail
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"; SCRIPT="${DIR}/aerial-build.sh"
TMPD="$(mktemp -d)"; trap 'rm -rf "$TMPD"' EXIT
export PATH="$TMPD/bin:$PATH" VANADIS_URL="http://127.0.0.1:4025" TMPD="$TMPD"
mkdir -p "$TMPD/bin"
cat << 'CURL_EOF' > "$TMPD/bin/curl"
#!/usr/bin/env bash
url=""; method="GET"
for ((i=1; i<=$#; i++)); do a="${!i}"; [[ "$a" =~ http:// ]] && url="$a"; [[ "$a" =~ ^(POST|GET)$ ]] && method="$a"; done
[ "$method" = "POST" ] && [[ "$url" =~ /builds$ ]] && [ ! -t 0 ] && cat > "$TMPD/last_body"
if [ "$method" = "GET" ] && [[ "$url" =~ /internal/checklist/handoff$ ]]; then
  [ -n "${MOCK_HANDOFF_RESP:-}" ] && echo "$MOCK_HANDOFF_RESP" || echo '{"active":false}'; exit 0
fi
if [ "$method" = "POST" ] && [[ "$url" =~ /internal/checklist/handoff/commit$ ]]; then
  echo "$url" >> "$TMPD/handoff_commits"; echo '{"detached":true}'; exit 0
fi
if [ "$method" = "POST" ] && [[ "$url" =~ /internal/checklist/handoff/abort$ ]]; then
  echo "$url" >> "$TMPD/handoff_aborts"; echo '{"aborted":true}'; exit 0
fi
[ -n "${MOCK_EXIT:-}" ] && exit "$MOCK_EXIT"
[ -n "${MOCK_STATUS:-}" ] && { echo '{"err":1}'; printf "\n%s" "$MOCK_STATUS"; exit 0; }
if [ "$method" = "POST" ] && [[ "$url" =~ /builds$ ]]; then
  resp_msg_id="${MOCK_RESP_MSG_ID-$(jq -r '.status_message_id // ""' "$TMPD/last_body" 2>/dev/null || true)}"
  printf '{"id":"b1","status_message_id":"%s","chunks":[{"id":"c1","chunk_index":0,"mode":"pr","repo":"aerial","title":"t","effort":"low","status":"pending","depends_on":[]}]}\n200' "$resp_msg_id"
  exit 0
fi
echo '{"id":"b1","status":"running"}'; printf "\n200"; exit 0
CURL_EOF
chmod +x "$TMPD/bin/curl"
assert() { "$@" || { echo "ASSERT FAILED: $*" >&2; exit 1; }; }
assert_fail() { ! "$@" 2>/dev/null || { echo "EXPECTED FAILURE: $*" >&2; exit 1; }; }
echo '{"chunks":[{"id":"c1","chunk_index":0,"mode":"pr","repo":"aerial","title":"t","effort":"low","depends_on":[]}]}' > "$TMPD/valid.json"
echo '{"quiet":true,"chunks":[{"id":"c1","chunk_index":0,"mode":"pr","repo":"aerial","title":"t","effort":"low","depends_on":[]}]}' > "$TMPD/quiet.json"
export ERI_HOOK_ENDPOINT="http://127.0.0.1:4028/internal/mcp-proxy/announce" ERI_DAEMON_ID="daemon-1" DISCORD_THREAD_ID="thr_101"

# 1. Matching channel & response status_message_id commits handoff
rm -f "$TMPD/handoff_commits" "$TMPD/handoff_aborts" "$TMPD/last_body"
MOCK_HANDOFF_RESP='{"active":true,"channel_id":"thr_101","message_id":"msg-99","items":["Inspect code","Write plan"],"started_at":"2026-11-29T19:30:00Z"}' "$SCRIPT" enqueue "$TMPD/valid.json" >/dev/null
assert [ "$(jq -r .status_message_id "$TMPD/last_body")" = "msg-99" ]
assert [ "$(jq -r .started_at "$TMPD/last_body")" = "2026-11-29T19:30:00Z" ]
assert [ "$(jq -r '.prep_steps | join(",")' "$TMPD/last_body")" = "Inspect code,Write plan" ]
assert grep -q "/internal/checklist/handoff/commit" "$TMPD/handoff_commits"
assert [ ! -e "$TMPD/handoff_aborts" ]

# 2. Failed enqueue (400) aborts and does not commit
rm -f "$TMPD/handoff_commits" "$TMPD/handoff_aborts"
assert_fail env MOCK_STATUS=400 MOCK_HANDOFF_RESP='{"active":true,"channel_id":"thr_101","message_id":"msg-99","items":["Inspect"],"started_at":"2026-11-29T19:30:00Z"}' "$SCRIPT" enqueue "$TMPD/valid.json"
assert [ ! -e "$TMPD/handoff_commits" ]
assert grep -q "/internal/checklist/handoff/abort" "$TMPD/handoff_aborts"

# 3. Quiet build skips handoff
rm -f "$TMPD/handoff_commits" "$TMPD/handoff_aborts" "$TMPD/last_body"
MOCK_HANDOFF_RESP='{"active":true,"channel_id":"thr_101","message_id":"msg-99","items":["Inspect"],"started_at":"2026-11-29T19:30:00Z"}' "$SCRIPT" enqueue "$TMPD/quiet.json" >/dev/null
assert [ "$(jq -r '.status_message_id // ""' "$TMPD/last_body")" = "" ]
assert [ ! -e "$TMPD/handoff_commits" ] && assert [ ! -e "$TMPD/handoff_aborts" ]

# 4. Mismatched response status_message_id aborts instead of committing
rm -f "$TMPD/handoff_commits" "$TMPD/handoff_aborts"
MOCK_RESP_MSG_ID="" MOCK_HANDOFF_RESP='{"active":true,"channel_id":"thr_101","message_id":"msg-99","items":["Inspect"],"started_at":"2026-11-29T19:30:00Z"}' "$SCRIPT" enqueue "$TMPD/valid.json" >/dev/null
assert [ ! -e "$TMPD/handoff_commits" ] && assert grep -q "/internal/checklist/handoff/abort" "$TMPD/handoff_aborts"

# 5. Mismatched channel_id aborts and does not inject
rm -f "$TMPD/handoff_commits" "$TMPD/handoff_aborts" "$TMPD/last_body"
MOCK_HANDOFF_RESP='{"active":true,"channel_id":"chan-other","message_id":"msg-99","items":["Inspect"],"started_at":"2026-11-29T19:30:00Z"}' "$SCRIPT" enqueue "$TMPD/valid.json" >/dev/null
assert [ "$(jq -r '.status_message_id // ""' "$TMPD/last_body")" = "" ]
assert [ ! -e "$TMPD/handoff_commits" ] && assert grep -q "/internal/checklist/handoff/abort" "$TMPD/handoff_aborts"

# 6. Transport timeout (acceptance unknown) neither commits nor aborts
rm -f "$TMPD/handoff_commits" "$TMPD/handoff_aborts"
assert_fail env MOCK_EXIT=28 MOCK_HANDOFF_RESP='{"active":true,"channel_id":"thr_101","message_id":"msg-99","items":["Inspect"],"started_at":"2026-11-29T19:30:00Z"}' "$SCRIPT" enqueue "$TMPD/valid.json"
assert [ ! -e "$TMPD/handoff_commits" ] && assert [ ! -e "$TMPD/handoff_aborts" ]

# 7. Ambiguous 504/502 gateway/timeout errors neither commit nor abort
for code in 504 502; do
  rm -f "$TMPD/handoff_commits" "$TMPD/handoff_aborts"
  assert_fail env MOCK_STATUS="$code" MOCK_HANDOFF_RESP='{"active":true,"channel_id":"thr_101","message_id":"msg-99","items":["Inspect"],"started_at":"2026-11-29T19:30:00Z"}' "$SCRIPT" enqueue "$TMPD/valid.json"
  assert [ ! -e "$TMPD/handoff_commits" ] && assert [ ! -e "$TMPD/handoff_aborts" ]
done

# 8. Second enqueue when inactive does not inject or commit
rm -f "$TMPD/handoff_commits" "$TMPD/handoff_aborts" "$TMPD/last_body"
MOCK_HANDOFF_RESP='{"active":false}' "$SCRIPT" enqueue "$TMPD/valid.json" >/dev/null
assert [ "$(jq -r '.status_message_id // ""' "$TMPD/last_body")" = "" ]
assert [ ! -e "$TMPD/handoff_commits" ] && assert [ ! -e "$TMPD/handoff_aborts" ]
echo "ok - aerial-build handoff tests passed"
