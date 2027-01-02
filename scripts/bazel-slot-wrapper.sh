#!/usr/bin/env bash
set -euo pipefail

resolve_bazel_real() { local b="${BAZEL_DEFAULT_BLAZE_BIN:-/usr/local/bin/blaze}" f="${BAZEL_DEFAULT_FALLBACK_BIN:-/usr/local/bin/bazelisk}"; if [ -n "${BAZEL_REAL_BIN:-}" ]; then BAZEL_REAL="$BAZEL_REAL_BIN"; elif [ -f "$b" ] && [ -x "$b" ]; then BAZEL_REAL="$b"; else BAZEL_REAL="$f"; fi; }; resolve_bazel_real; export BLAZE_SERVER_MODE="${BLAZE_SERVER_MODE:-daemon}"

# Pass through when --output_base is already set in startup args.
prev_takes_val=0
for arg in "$@"; do
    if [ "$prev_takes_val" = "1" ]; then prev_takes_val=0; continue; fi
    case "$arg" in
        --) break ;;
        --output_base=*|--output_base) exec "$BAZEL_REAL" "$@" ;;
        --output_user_root|--bazelrc|--blazerc|--host_jvm_args|--host_jvm_profile|--max_idle_secs|--connect_timeout_secs|--io_nice_level|--install_base|--server_javabase|--unix_digest_hash_attribute_name|--digest_function|--macos_qos_class|--local_startup_timeout_secs|--command_port) prev_takes_val=1 ;;
        -*) ;;
        *) break ;;
    esac
done

# Pass through when ~/.bazelrc defines a non-comment --output_base=.
if [ -n "${HOME:-}" ] && [ -f "${HOME}/.bazelrc" ] && grep -Eq '^[[:space:]]*([^#[:space:]][^#]*)?--output_base=' "${HOME}/.bazelrc"; then
    exec "$BAZEL_REAL" "$@"
fi
command -v flock >/dev/null 2>&1 || exec "$BAZEL_REAL" "$@"

resolve_slot_root() {
    if [ -n "${BAZEL_SLOTS_ROOT:-}" ]; then printf '%s\n' "$BAZEL_SLOTS_ROOT"; return 0; fi
    for c in /data/bazel-slots/agent-aerial /data/bazel-slots /data/cache/bazel-slots/agent-aerial /data/cache; do
        [ -d "$c" ] && [ -w "$c" ] || continue
        case "$c" in */agent-aerial) printf '%s\n' "$c" ;; */bazel-slots) printf '%s/agent-aerial\n' "$c" ;; *) printf '%s/bazel-slots/agent-aerial\n' "$c" ;; esac
        return 0
    done
    return 1
}

root="$(resolve_slot_root)" || exec "$BAZEL_REAL" "$@"
mkdir -p "$root" 2>/dev/null && [ -w "$root" ] || exec "$BAZEL_REAL" "$@"

parse_pos_int() {
    local v="$1" d="$2"
    case "$v" in ''|*[!0-9]*) printf '%s\n' "$d"; return 0 ;; esac
    v=$((10#$v)); [ "$v" -ge 1 ] || v="$d"; printf '%s\n' "$v"
}
check_stderr_alive() {
    local p="${BASHPID:-$$}" t=""
    if [ -d "/proc/$p/fd" ]; then
        [ -e "/proc/$p/fd/2" ] || [ -L "/proc/$p/fd/2" ] || return 1
        command -v readlink >/dev/null 2>&1 && t="$(readlink "/proc/$p/fd/2" 2>/dev/null || true)" || true
        case "$t" in *'(deleted)') return 1 ;; esac
    fi
    printf '' >&2
}

max="$(parse_pos_int "${BAZEL_SLOTS_MAX:-1}" 1)"
ws_root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
SLOT_DIR="" SLOT_FD_OPEN=0

release_slot() {
    if [ "${SLOT_FD_OPEN:-0}" = "1" ]; then { exec 9>&-; } 2>/dev/null || true; SLOT_FD_OPEN=0; fi
}
try_slot() {
    local r="$1" i="$2" m="${3--n}"
    { exec 9>"$r/slot-$i.lock"; } 2>/dev/null || return 2
    if flock ${m:+$m} 9; then
        printf '%s\n' "$ws_root" > "$r/slot-$i.last-ws" 2>/dev/null || true
        SLOT_DIR="$r/slot-$i"; SLOT_FD_OPEN=1; trap release_slot EXIT; return 0
    fi
    { exec 9>&-; } 2>/dev/null || true; return 1
}
try_all_slots() {
    local start="${1:-0}" any=0 o idx rc
    for ((o = 0; o < max; o++)); do
        idx=$(((start + o) % max)); rc=0; try_slot "$root" "$idx" || rc=$?
        [ "$rc" -eq 0 ] && return 0; [ "$rc" -eq 1 ] && any=1
    done
    [ "$any" -eq 1 ] && return 1 || return 2
}
acquire_slot() {
    local i last_ws rc poll hb slp t0 now last_hb sidx
    for ((i = 0; i < max; i++)); do
        last_ws=""; [ -f "$root/slot-$i.last-ws" ] && IFS= read -r last_ws < "$root/slot-$i.last-ws" 2>/dev/null || true
        [ "$last_ws" = "$ws_root" ] && try_slot "$root" "$i" && return 0
    done
    rc=0; try_all_slots 0 || rc=$?; [ "$rc" -eq 0 ] && return 0; [ "$rc" -eq 2 ] && return 1
    poll="$(parse_pos_int "${BAZEL_SLOT_POLL_SECS:-5}" 5)"
    hb="$(parse_pos_int "${BAZEL_SLOT_HEARTBEAT_SECS:-10}" 10)"
    slp="$poll"; [ "$hb" -lt "$slp" ] && slp="$hb"
    t0="$SECONDS"; last_hb="$t0"; sidx=$(($$ % max))
    while true; do
        check_stderr_alive || { release_slot; exit 1; }
        now="$SECONDS"
        if [ "$((now - last_hb))" -ge "$hb" ]; then
            printf '[bazel-slot] waiting for slot (elapsed %ss, slots=%s)...\n' "$((now - t0))" "$max" >&2 || { release_slot; exit 1; }
            last_hb="$now"
        fi
        sleep "$slp" 9>&-; check_stderr_alive || { release_slot; exit 1; }
        rc=0; try_all_slots "$sidx" || rc=$?; [ "$rc" -eq 0 ] && return 0; [ "$rc" -eq 2 ] && return 1
        sidx=$(((sidx + 1) % max))
    done
}
acquire_slot || exec "$BAZEL_REAL" "$@"; rc=0; "$BAZEL_REAL" --output_base="$SLOT_DIR" "$@" 9>&- || rc=$?; exit "$rc"
