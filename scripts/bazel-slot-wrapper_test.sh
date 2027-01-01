#!/usr/bin/env bash
set -euo pipefail

SCRIPT="$(pwd)/scripts/bazel-slot-wrapper.sh"
[ -x "$SCRIPT" ] || SCRIPT="$(dirname "${BASH_SOURCE[0]}")/bazel-slot-wrapper.sh"
TMP="$(mktemp -d "${TEST_TMPDIR:-/tmp}/bazel-slot-wrapper-test.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

assert_eq() { [ "$1" = "$2" ] || { echo "FAIL ($3): expected='$1' actual='$2'" >&2; exit 1; }; }

FAKE_BAZEL="$TMP/fake-bazelisk.sh"
cat > "$FAKE_BAZEL" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if { true >&9; } 2>/dev/null; then echo "FAIL: FD 9 leaked into child" >&2; exit 98; fi
[ -n "${FAKE_BAZEL_STARTED_FILE:-}" ] && printf 'started\n' > "$FAKE_BAZEL_STARTED_FILE"
[ -n "${FAKE_BAZEL_LOG:-}" ] && printf '%s\n' "$*" > "$FAKE_BAZEL_LOG"
exit "${FAKE_BAZEL_EXIT:-0}"
EOF
chmod +x "$FAKE_BAZEL"

TEST_HOME="$TMP/home"
mkdir -p "$TEST_HOME"
run_wrap() { local ws="$1" home="$2" root="$3" max="$4" log="$5"; shift 5; (cd "$ws" && HOME="$home" BAZEL_REAL_BIN="$FAKE_BAZEL" BAZEL_SLOTS_ROOT="$root" BAZEL_SLOTS_MAX="$max" FAKE_BAZEL_LOG="$log" "$SCRIPT" "$@"); }

# (a) Auto-inject --output_base=$root/slot-0, record .last-ws, close FD 9, forward exit code.
ROOT_A="$TMP/slots-a" WS_A="$TMP/ws-a" LOG_A="$TMP/log-a"
mkdir -p "$WS_A"
rc=0; (FAKE_BAZEL_EXIT=42 run_wrap "$WS_A" "$TEST_HOME" "$ROOT_A" 1 "$LOG_A" test //scripts:all) || rc=$?
assert_eq "42" "$rc" "exit code forwarding"
assert_eq "--output_base=$ROOT_A/slot-0 test //scripts:all" "$(cat "$LOG_A")" "auto inject slot-0"
assert_eq "$WS_A" "$(cat "$ROOT_A/slot-0.last-ws")" "last-ws recorded"

# (b) Workspace-affinity slot reuse with BAZEL_SLOTS_MAX=2.
ROOT_B="$TMP/slots-b" WS_B1="$TMP/ws-b1" WS_B2="$TMP/ws-b2" LOG_B="$TMP/log-b"
mkdir -p "$ROOT_B" "$WS_B1" "$WS_B2"
(exec 8>"$ROOT_B/slot-0.lock"; flock 8; run_wrap "$WS_B2" "$TEST_HOME" "$ROOT_B" 2 "$LOG_B" build //...)
assert_eq "--output_base=$ROOT_B/slot-1 build //..." "$(cat "$LOG_B")" "second ws takes free slot-1"
assert_eq "$WS_B2" "$(cat "$ROOT_B/slot-1.last-ws")" "slot-1 last-ws recorded"
run_wrap "$WS_B2" "$TEST_HOME" "$ROOT_B" 2 "$LOG_B" info output_base
assert_eq "--output_base=$ROOT_B/slot-1 info output_base" "$(cat "$LOG_B")" "affinity reuses slot-1"
run_wrap "$WS_B1" "$TEST_HOME" "$ROOT_B" 2 "$LOG_B" info output_base
assert_eq "--output_base=$ROOT_B/slot-0 info output_base" "$(cat "$LOG_B")" "unaffiliated ws takes slot-0"

# (c) Passthrough without locking for --output_base=... / --output_base <dir> / ~/.bazelrc.
ROOT_C="$TMP/slots-c" LOG_C="$TMP/log-c" RC_HOME="$TMP/rc-home" COMMENT_HOME="$TMP/comment-home"
mkdir -p "$ROOT_C" "$RC_HOME" "$COMMENT_HOME"
printf 'startup --output_base=/tmp/from-rc\n' > "$RC_HOME/.bazelrc"
printf '# startup --output_base=/tmp/ignored\nbuild --color=no # --output_base=/tmp/ignored\n' > "$COMMENT_HOME/.bazelrc"
(
    exec 8>"$ROOT_C/slot-0.lock"; flock 8
    run_wrap "$WS_A" "$TEST_HOME" "$ROOT_C" 1 "$LOG_C" --output_base=/tmp/ob1 build //...
    assert_eq "--output_base=/tmp/ob1 build //..." "$(cat "$LOG_C")" "passthrough --output_base=..."
    run_wrap "$WS_A" "$TEST_HOME" "$ROOT_C" 1 "$LOG_C" --output_base /tmp/ob2 build //...
    assert_eq "--output_base /tmp/ob2 build //..." "$(cat "$LOG_C")" "passthrough --output_base <dir>"
    run_wrap "$WS_A" "$TEST_HOME" "$ROOT_C" 1 "$LOG_C" --bazelrc /tmp/c.rc --output_base=/tmp/ob3 test //...
    assert_eq "--bazelrc /tmp/c.rc --output_base=/tmp/ob3 test //..." "$(cat "$LOG_C")" "passthrough after --bazelrc"
    run_wrap "$WS_A" "$RC_HOME" "$ROOT_C" 1 "$LOG_C" test //...
    assert_eq "test //..." "$(cat "$LOG_C")" "passthrough from ~/.bazelrc"
)
run_wrap "$WS_A" "$COMMENT_HOME" "$ROOT_C" 1 "$LOG_C" test //...
assert_eq "--output_base=$ROOT_C/slot-0 test //..." "$(cat "$LOG_C")" "commented bazelrc still acquires slot"

# (d) Blocking/queuing when all slots are held (closing inherited FDs 7/8 in child).
ROOT_D="$TMP/slots-d" LOG_D="$TMP/log-d" STARTED_D="$TMP/started-d"
mkdir -p "$ROOT_D"
exec 7>"$ROOT_D/slot-0.lock"; exec 8>"$ROOT_D/slot-1.lock"
flock 7; flock 8
(FAKE_BAZEL_STARTED_FILE="$STARTED_D" run_wrap "$WS_A" "$TEST_HOME" "$ROOT_D" 2 "$LOG_D" test //...) 7>&- 8>&- &
WAIT_PID=$!
sleep 0.2
[ ! -e "$STARTED_D" ] || { echo "FAIL (blocking): started while all slots locked" >&2; exit 1; }
exec 7>&-; exec 8>&-; wait "$WAIT_PID"
[ -e "$STARTED_D" ] || { echo "FAIL (blocking): did not run after release" >&2; exit 1; }
flock -n "$ROOT_D/slot-0.lock" true || { echo "FAIL (lock leak): slot-0.lock held" >&2; exit 1; }
flock -n "$ROOT_D/slot-1.lock" true || { echo "FAIL (lock leak): slot-1.lock held" >&2; exit 1; }
case "$(cat "$LOG_D")" in
    "--output_base=$ROOT_D/slot-0 test //..."|"--output_base=$ROOT_D/slot-1 test //...") ;;
    *) echo "FAIL (blocking): unexpected args: $(cat "$LOG_D")" >&2; exit 1 ;;
esac

# (e) Ignore BAZEL_SLOTS_DISABLE=1.
ROOT_E="$TMP/slots-e" LOG_E="$TMP/log-e"
(BAZEL_SLOTS_DISABLE=1 run_wrap "$WS_A" "$TEST_HOME" "$ROOT_E" 1 "$LOG_E" build //...)
assert_eq "--output_base=$ROOT_E/slot-0 build //..." "$(cat "$LOG_E")" "BAZEL_SLOTS_DISABLE ignored"
assert_eq "$WS_A" "$(cat "$ROOT_E/slot-0.last-ws")" "last-ws recorded with BAZEL_SLOTS_DISABLE=1"

# (f) Invalid/zero BAZEL_SLOTS_MAX falls back to 1 (slot-0).
ROOT_F="$TMP/slots-f" LOG_F="$TMP/log-f"
for bad_max in "" "0" "00" "abc"; do
    run_wrap "$WS_A" "$TEST_HOME" "$ROOT_F" "$bad_max" "$LOG_F" info release
    assert_eq "--output_base=$ROOT_F/slot-0 info release" "$(cat "$LOG_F")" "invalid max='$bad_max' fallback"
done

echo "PASS"
