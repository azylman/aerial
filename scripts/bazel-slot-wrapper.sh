#!/usr/bin/env bash
set -euo pipefail

BAZEL_REAL="${BAZEL_REAL_BIN:-/usr/local/bin/bazelisk}"

# Pass through directly when --output_base is already set in startup args
# (preserving callers like scripts/verify.sh that hold their own full-run lock).
prev_takes_val=0
for arg in "$@"; do
    if [ "$prev_takes_val" = "1" ]; then prev_takes_val=0; continue; fi
    case "$arg" in
        --) break ;;
        --output_base=*|--output_base) exec "$BAZEL_REAL" "$@" ;;
        --output_user_root|--bazelrc|--blazerc|--host_jvm_args|--host_jvm_profile|--max_idle_secs|--connect_timeout_secs|--io_nice_level|--install_base|--server_javabase|--unix_digest_hash_attribute_name|--digest_function|--macos_qos_class|--local_startup_timeout_secs|--command_port)
            prev_takes_val=1 ;;
        -*) ;;
        *) break ;;
    esac
done

# Pass through directly when ~/.bazelrc defines a non-comment --output_base=.
if [ -n "${HOME:-}" ] && [ -f "${HOME}/.bazelrc" ] && grep -Eq '^[[:space:]]*([^#[:space:]][^#]*)?--output_base=' "${HOME}/.bazelrc"; then
    exec "$BAZEL_REAL" "$@"
fi
command -v flock >/dev/null 2>&1 || exec "$BAZEL_REAL" "$@"

resolve_slot_root() {
    if [ -n "${BAZEL_SLOTS_ROOT:-}" ]; then printf '%s\n' "$BAZEL_SLOTS_ROOT"; return 0; fi
    for candidate in /data/bazel-slots/agent-aerial /data/bazel-slots /data/cache/bazel-slots/agent-aerial /data/cache; do
        if [ -d "$candidate" ] && [ -w "$candidate" ]; then
            case "$candidate" in
                */agent-aerial) printf '%s\n' "$candidate" ;;
                */bazel-slots) printf '%s/agent-aerial\n' "$candidate" ;;
                *) printf '%s/bazel-slots/agent-aerial\n' "$candidate" ;;
            esac
            return 0
        fi
    done
    return 1
}

root="$(resolve_slot_root)" || exec "$BAZEL_REAL" "$@"
mkdir -p "$root" 2>/dev/null && [ -w "$root" ] || exec "$BAZEL_REAL" "$@"

max="${BAZEL_SLOTS_MAX:-1}"
case "$max" in ''|*[!0-9]*) max=1 ;; esac
max=$((10#$max))
[ "$max" -ge 1 ] || max=1

ws_root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
SLOT_DIR=""
SLOT_FD_OPEN=0

release_slot() {
    if [ "${SLOT_FD_OPEN:-0}" = "1" ]; then
        { exec 9>&-; } 2>/dev/null || true
        SLOT_FD_OPEN=0
    fi
}

try_slot() {
    local slot_root="$1" i="$2" mode="${3--n}"
    { exec 9>"$slot_root/slot-$i.lock"; } 2>/dev/null || return 1
    if flock ${mode:+$mode} 9; then
        printf '%s\n' "$ws_root" > "$slot_root/slot-$i.last-ws" 2>/dev/null || true
        SLOT_DIR="$slot_root/slot-$i"; SLOT_FD_OPEN=1; trap release_slot EXIT; return 0
    fi
    { exec 9>&-; } 2>/dev/null || true; return 1
}

acquire_slot() {
    local i last_ws
    for ((i = 0; i < max; i++)); do
        last_ws=""; [ -f "$root/slot-$i.last-ws" ] && IFS= read -r last_ws < "$root/slot-$i.last-ws" 2>/dev/null || true
        [ "$last_ws" = "$ws_root" ] && try_slot "$root" "$i" && return 0
    done
    for ((i = 0; i < max; i++)); do try_slot "$root" "$i" && return 0; done
    try_slot "$root" "$(($$ % max))" ""
}

acquire_slot || exec "$BAZEL_REAL" "$@"
rc=0
"$BAZEL_REAL" --output_base="$SLOT_DIR" "$@" 9>&- || rc=$?
exit "$rc"
