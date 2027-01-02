#!/usr/bin/env bash
set -euo pipefail
SCRIPT="$(pwd)/scripts/bazel-slot-wrapper.sh"; [ -x "$SCRIPT" ] || SCRIPT="$(dirname "${BASH_SOURCE[0]}")/bazel-slot-wrapper.sh"
TMP="$(mktemp -d "${TEST_TMPDIR:-/tmp}/bazel-slot-wrapper-test.XXXXXX")"; trap 'rm -rf "$TMP"' EXIT
assert_eq() { [ "$1" = "$2" ] || { echo "FAIL ($3): expected='$1' actual='$2'" >&2; exit 1; }; }
assert_orphan_exit() {
    local label="$1" pid="$2" started="$3" out="$4" iters="$5" exited=0 rc=0
    for _ in $(seq 1 "$iters"); do kill -0 "$pid" 2>/dev/null || { exited=1; break; }; sleep 0.1; done
    [ "$exited" -eq 1 ] || { kill -9 "$pid" 2>/dev/null || true; exec 7>&-; echo "FAIL ($label): waiter did not exit promptly" >&2; exit 1; }
    wait "$pid" || rc=$?; exec 7>&-
    [ "$rc" -ne 0 ] || { echo "FAIL ($label): expected non-zero exit code" >&2; exit 1; }
    [ ! -e "$started" ] || { echo "FAIL ($label): bazel started despite dead stderr" >&2; exit 1; }
    [ ! -s "$out" ] || { echo "FAIL ($label): unexpected stdout: $(cat "$out")" >&2; exit 1; }
}
FAKE_BAZEL="$TMP/fake-blaze.sh"
cat > "$FAKE_BAZEL" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if { true >&9; } 2>/dev/null; then echo "FAIL: FD 9 leaked into child" >&2; exit 98; fi
[ -n "${FAKE_BAZEL_STARTED_FILE:-}" ] && printf 'started\n' > "$FAKE_BAZEL_STARTED_FILE"
[ -n "${FAKE_BAZEL_LOG:-}" ] && printf '%s\n' "$*" > "$FAKE_BAZEL_LOG"
exit "${FAKE_BAZEL_EXIT:-0}"
EOF
chmod +x "$FAKE_BAZEL"
TEST_HOME="$TMP/home"; mkdir -p "$TEST_HOME"
run_wrap() { local ws="$1" home="$2" root="$3" max="$4" log="$5"; shift 5; (cd "$ws" && HOME="$home" BAZEL_REAL_BIN="$FAKE_BAZEL" BAZEL_SLOTS_ROOT="$root" BAZEL_SLOTS_MAX="$max" FAKE_BAZEL_LOG="$log" "$SCRIPT" "$@"); }

# (a) Auto-inject --output_base=$root/slot-0, record .last-ws, close FD 9, forward exit code.
ROOT_A="$TMP/slots-a" WS_A="$TMP/ws-a" LOG_A="$TMP/log-a"; mkdir -p "$WS_A"
rc=0; (FAKE_BAZEL_EXIT=42 run_wrap "$WS_A" "$TEST_HOME" "$ROOT_A" 1 "$LOG_A" test //scripts:all) || rc=$?
assert_eq "42" "$rc" "exit code forwarding"; assert_eq "--output_base=$ROOT_A/slot-0 test //scripts:all" "$(cat "$LOG_A")" "auto inject slot-0"; assert_eq "$WS_A" "$(cat "$ROOT_A/slot-0.last-ws")" "last-ws recorded"

# (b) Workspace-affinity slot reuse with BAZEL_SLOTS_MAX=2.
ROOT_B="$TMP/slots-b" WS_B1="$TMP/ws-b1" WS_B2="$TMP/ws-b2" LOG_B="$TMP/log-b"; mkdir -p "$ROOT_B" "$WS_B1" "$WS_B2"
(exec 8>"$ROOT_B/slot-0.lock"; flock 8; run_wrap "$WS_B2" "$TEST_HOME" "$ROOT_B" 2 "$LOG_B" build //...)
assert_eq "--output_base=$ROOT_B/slot-1 build //..." "$(cat "$LOG_B")" "second ws takes free slot-1"; assert_eq "$WS_B2" "$(cat "$ROOT_B/slot-1.last-ws")" "slot-1 last-ws recorded"
run_wrap "$WS_B2" "$TEST_HOME" "$ROOT_B" 2 "$LOG_B" info output_base; assert_eq "--output_base=$ROOT_B/slot-1 info output_base" "$(cat "$LOG_B")" "affinity reuses slot-1"
run_wrap "$WS_B1" "$TEST_HOME" "$ROOT_B" 2 "$LOG_B" info output_base; assert_eq "--output_base=$ROOT_B/slot-0 info output_base" "$(cat "$LOG_B")" "unaffiliated ws takes slot-0"
# (c) Passthrough without locking for --output_base=... / --output_base <dir> / ~/.bazelrc.
ROOT_C="$TMP/slots-c" LOG_C="$TMP/log-c" RC_HOME="$TMP/rc-home" COMMENT_HOME="$TMP/comment-home"; mkdir -p "$ROOT_C" "$RC_HOME" "$COMMENT_HOME"
printf 'startup --output_base=/tmp/from-rc\n' > "$RC_HOME/.bazelrc"; printf '# startup --output_base=/tmp/ignored\nbuild --color=no # --output_base=/tmp/ignored\n' > "$COMMENT_HOME/.bazelrc"
(   exec 8>"$ROOT_C/slot-0.lock"; flock 8
    run_wrap "$WS_A" "$TEST_HOME" "$ROOT_C" 1 "$LOG_C" --output_base=/tmp/ob1 build //...; assert_eq "--output_base=/tmp/ob1 build //..." "$(cat "$LOG_C")" "passthrough --output_base=..."
    run_wrap "$WS_A" "$TEST_HOME" "$ROOT_C" 1 "$LOG_C" --output_base /tmp/ob2 build //...; assert_eq "--output_base /tmp/ob2 build //..." "$(cat "$LOG_C")" "passthrough --output_base <dir>"
    run_wrap "$WS_A" "$TEST_HOME" "$ROOT_C" 1 "$LOG_C" --bazelrc /tmp/c.rc --output_base=/tmp/ob3 test //...; assert_eq "--bazelrc /tmp/c.rc --output_base=/tmp/ob3 test //..." "$(cat "$LOG_C")" "passthrough after --bazelrc"
    run_wrap "$WS_A" "$RC_HOME" "$ROOT_C" 1 "$LOG_C" test //...; assert_eq "test //..." "$(cat "$LOG_C")" "passthrough from ~/.bazelrc"
)
run_wrap "$WS_A" "$COMMENT_HOME" "$ROOT_C" 1 "$LOG_C" test //...; assert_eq "--output_base=$ROOT_C/slot-0 test //..." "$(cat "$LOG_C")" "commented bazelrc still acquires slot"

# (d) Blocking/queuing when all slots are held (closing inherited FDs 7/8 in child).
ROOT_D="$TMP/slots-d" LOG_D="$TMP/log-d" STARTED_D="$TMP/started-d"; mkdir -p "$ROOT_D"; exec 7>"$ROOT_D/slot-0.lock" 8>"$ROOT_D/slot-1.lock"; flock 7; flock 8
(BAZEL_SLOT_POLL_SECS=1 BAZEL_SLOT_HEARTBEAT_SECS=30 FAKE_BAZEL_STARTED_FILE="$STARTED_D" run_wrap "$WS_A" "$TEST_HOME" "$ROOT_D" 2 "$LOG_D" test //...) 7>&- 8>&- &
WAIT_PID=$!; sleep 0.2; [ ! -e "$STARTED_D" ] || { echo "FAIL (blocking): started while all slots locked" >&2; exit 1; }
exec 7>&- 8>&-; wait "$WAIT_PID"; [ -e "$STARTED_D" ] || { echo "FAIL (blocking): did not run after release" >&2; exit 1; }
flock -n "$ROOT_D/slot-0.lock" true && flock -n "$ROOT_D/slot-1.lock" true || { echo "FAIL (lock leak): slot lock held" >&2; exit 1; }
case "$(cat "$LOG_D")" in "--output_base=$ROOT_D/slot-0 test //..."|"--output_base=$ROOT_D/slot-1 test //...") ;; *) echo "FAIL (blocking): unexpected args: $(cat "$LOG_D")" >&2; exit 1 ;; esac
# (e) Ignore BAZEL_SLOTS_DISABLE=1. (f) Invalid/zero BAZEL_SLOTS_MAX falls back to 1 (slot-0).
ROOT_E="$TMP/slots-e" LOG_E="$TMP/log-e"; (BAZEL_SLOTS_DISABLE=1 run_wrap "$WS_A" "$TEST_HOME" "$ROOT_E" 1 "$LOG_E" build //...)
assert_eq "--output_base=$ROOT_E/slot-0 build //..." "$(cat "$LOG_E")" "BAZEL_SLOTS_DISABLE ignored"; assert_eq "$WS_A" "$(cat "$ROOT_E/slot-0.last-ws")" "last-ws recorded with BAZEL_SLOTS_DISABLE=1"
ROOT_F="$TMP/slots-f" LOG_F="$TMP/log-f"
for bad_max in "" "0" "00" "abc"; do run_wrap "$WS_A" "$TEST_HOME" "$ROOT_F" "$bad_max" "$LOG_F" info release; assert_eq "--output_base=$ROOT_F/slot-0 info release" "$(cat "$LOG_F")" "invalid max='$bad_max' fallback"; done
# (g) Acquire whichever slot frees first across all slots (not pinned to $$ % max).
for free_slot in 0 1; do
    ROOT_G="$TMP/slots-g-$free_slot" LOG_G="$TMP/log-g-$free_slot" STARTED_G="$TMP/started-g-$free_slot"; mkdir -p "$ROOT_G"; exec 7>"$ROOT_G/slot-0.lock" 8>"$ROOT_G/slot-1.lock"; flock 7; flock 8
    (BAZEL_SLOT_POLL_SECS=1 BAZEL_SLOT_HEARTBEAT_SECS=30 FAKE_BAZEL_STARTED_FILE="$STARTED_G" run_wrap "$WS_A" "$TEST_HOME" "$ROOT_G" 2 "$LOG_G" build //...) 7>&- 8>&- &
    WAIT_PID=$!; sleep 0.2; [ ! -e "$STARTED_G" ] || { echo "FAIL (round-robin slot-$free_slot): started while all slots locked" >&2; exit 1; }
    if [ "$free_slot" -eq 0 ]; then exec 7>&-; else exec 8>&-; fi; wait "$WAIT_PID"; if [ "$free_slot" -eq 0 ]; then exec 8>&-; else exec 7>&-; fi
    assert_eq "--output_base=$ROOT_G/slot-$free_slot build //..." "$(cat "$LOG_G")" "acquires freed slot-$free_slot"
done
# (h) Emit periodic heartbeat lines on stderr while waiting.
ROOT_H="$TMP/slots-h" LOG_H="$TMP/log-h" ERR_H="$TMP/err-h" STARTED_H="$TMP/started-h"; mkdir -p "$ROOT_H"; exec 7>"$ROOT_H/slot-0.lock"; flock 7
(BAZEL_SLOT_POLL_SECS=1 BAZEL_SLOT_HEARTBEAT_SECS=1 FAKE_BAZEL_STARTED_FILE="$STARTED_H" run_wrap "$WS_A" "$TEST_HOME" "$ROOT_H" 1 "$LOG_H" test //...) 7>&- 2>"$ERR_H" &
WAIT_PID=$!; sleep 2.4; [ ! -e "$STARTED_H" ] || { echo "FAIL (heartbeat): started while slot locked" >&2; exit 1; }; exec 7>&-; wait "$WAIT_PID"
hb_count="$(grep -Ec '^\[bazel-slot\] waiting for slot \(elapsed [0-9]+s, slots=1\)\.\.\.$' "$ERR_H" || true)"
[ "$hb_count" -ge 2 ] || { echo "FAIL (heartbeat): expected >=2 heartbeat lines, got $hb_count; stderr=$(cat "$ERR_H")" >&2; exit 1; }
assert_eq "--output_base=$ROOT_H/slot-0 test //..." "$(cat "$LOG_H")" "heartbeat run acquires slot-0"
# (i) Exit promptly when stderr pipe is broken while waiting.
ROOT_I="$TMP/slots-i" LOG_I="$TMP/log-i" OUT_I="$TMP/out-i" STARTED_I="$TMP/started-i"; mkdir -p "$ROOT_I"; exec 7>"$ROOT_I/slot-0.lock"; flock 7
(BAZEL_SLOT_POLL_SECS=1 BAZEL_SLOT_HEARTBEAT_SECS=1 FAKE_BAZEL_STARTED_FILE="$STARTED_I" run_wrap "$WS_A" "$TEST_HOME" "$ROOT_I" 1 "$LOG_I" test //...) 7>&- >"$OUT_I" 2> >(exit 0) &
assert_orphan_exit "broken-stderr" "$!" "$STARTED_I" "$OUT_I" 50
# (j) Exit promptly when stderr points to a deleted target (Linux /proc guard).
if [ -d "/proc/$$/fd" ] && command -v readlink >/dev/null 2>&1; then
    ROOT_J="$TMP/slots-j" LOG_J="$TMP/log-j" OUT_J="$TMP/out-j" STARTED_J="$TMP/started-j" DEL_ERR="$TMP/del-err"; mkdir -p "$ROOT_J"; touch "$DEL_ERR"; exec 6>"$DEL_ERR"; rm -f "$DEL_ERR"; exec 7>"$ROOT_J/slot-0.lock"; flock 7
    (BAZEL_SLOT_POLL_SECS=1 BAZEL_SLOT_HEARTBEAT_SECS=1 FAKE_BAZEL_STARTED_FILE="$STARTED_J" run_wrap "$WS_A" "$TEST_HOME" "$ROOT_J" 1 "$LOG_J" test //...) 7>&- >"$OUT_J" 2>&6 &
    WAIT_PID=$!; exec 6>&-; assert_orphan_exit "deleted-stderr" "$WAIT_PID" "$STARTED_J" "$OUT_J" 30
fi
# (k) Binary selection: BAZEL_REAL_BIN override > executable blaze > bazelisk fallback.
ROOT_K="$TMP/slots-k" LOG_K="$TMP/log-k" FB="$TMP/blaze.sh" FF="$TMP/bazelisk.sh" FO="$TMP/override.sh" NB="$TMP/nonexec.sh" DB="$TMP/dir-blaze"; mkdir -p "$ROOT_K" "$DB"
for s in "blaze:$FB" "bazelisk:$FF" "override:$FO"; do printf '#!/usr/bin/env bash\nprintf "%s:%%s\\n" "$*" > "$FAKE_BAZEL_LOG"\n' "${s%%:*}" > "${s#*:}"; chmod +x "${s#*:}"; done
printf '#!/usr/bin/env bash\nexit 99\n' > "$NB"; chmod -x "$NB"
run_sel() { (cd "$WS_A" && HOME="$TEST_HOME" BAZEL_DEFAULT_BLAZE_BIN="$1" BAZEL_DEFAULT_FALLBACK_BIN="$FF" BAZEL_SLOTS_ROOT="$ROOT_K" BAZEL_SLOTS_MAX=1 FAKE_BAZEL_LOG="$LOG_K" "$SCRIPT" version); }
BAZEL_REAL_BIN="$FO" run_sel "$FB"; assert_eq "override:--output_base=$ROOT_K/slot-0 version" "$(cat "$LOG_K")" "override precedence"
(unset BAZEL_REAL_BIN && run_sel "$FB"); assert_eq "blaze:--output_base=$ROOT_K/slot-0 version" "$(cat "$LOG_K")" "default prefers blaze"
BAZEL_REAL_BIN="" run_sel "$FB"; assert_eq "blaze:--output_base=$ROOT_K/slot-0 version" "$(cat "$LOG_K")" "empty override prefers blaze"
for m in "$TMP/missing" "$NB" "$DB"; do (unset BAZEL_REAL_BIN && run_sel "$m"); assert_eq "bazelisk:--output_base=$ROOT_K/slot-0 version" "$(cat "$LOG_K")" "fallback for $m"; done
# (l) Default BLAZE_SERVER_MODE to daemon when unset, preserve explicit override.
ROOT_L="$TMP/slots-l" LOG_L="$TMP/log-l" MODE_BIN="$TMP/mode-blaze.sh"; mkdir -p "$ROOT_L"; printf '#!/usr/bin/env bash\nprintf "%%s\\n" "${BLAZE_SERVER_MODE:-}" > "$FAKE_BAZEL_LOG"\n' > "$MODE_BIN"; chmod +x "$MODE_BIN"
(unset BLAZE_SERVER_MODE && cd "$WS_A" && HOME="$TEST_HOME" BAZEL_REAL_BIN="$MODE_BIN" BAZEL_SLOTS_ROOT="$ROOT_L" BAZEL_SLOTS_MAX=1 FAKE_BAZEL_LOG="$LOG_L" "$SCRIPT" version); assert_eq "daemon" "$(cat "$LOG_L")" "default BLAZE_SERVER_MODE=daemon"
(cd "$WS_A" && BLAZE_SERVER_MODE=inprocess HOME="$TEST_HOME" BAZEL_REAL_BIN="$MODE_BIN" BAZEL_SLOTS_ROOT="$ROOT_L" BAZEL_SLOTS_MAX=1 FAKE_BAZEL_LOG="$LOG_L" "$SCRIPT" version); assert_eq "inprocess" "$(cat "$LOG_L")" "preserve explicit BLAZE_SERVER_MODE=inprocess"
echo "PASS"
