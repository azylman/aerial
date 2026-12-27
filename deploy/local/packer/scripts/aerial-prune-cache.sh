#!/usr/bin/env bash
set -euo pipefail
CACHE_DIR="${AERIAL_CACHE_DIR:-/var/lib/aerial/ci-cache}" STATE_DIR="${AERIAL_STATE_DIR:-/var/lib/aerial}" ROOT_DIR="${AERIAL_ROOT_DIR:-/}"
K3S_BIN="${AERIAL_K3S_BIN:-/usr/local/bin/k3s}" EMERGENCY_THRESHOLD="${AERIAL_EMERGENCY_THRESHOLD:-80}" CACHE_MIN_SHARE_PCT="${AERIAL_CACHE_MIN_SHARE_PCT:-5}"
REPO_CONTENTS_MAX_KB="${AERIAL_REPO_CONTENTS_MAX_KB:-2621440}" REPO_CACHE_MAX_KB="${AERIAL_REPO_CACHE_MAX_KB:-1572864}"
GO_BUILD_MAX_KB="${AERIAL_GO_BUILD_MAX_KB:-1572864}" GO_PKG_MAX_KB="${AERIAL_GO_PKG_MAX_KB:-1572864}" MODE="normal"
for arg in "$@"; do
  case "$arg" in
    --pre-rollout) MODE="pre-rollout" ;;
    --help|-h) echo "Usage: aerial-prune-cache.sh [--pre-rollout]"; exit 0 ;;
    *) echo "aerial-prune-cache: unknown argument: $arg" >&2; exit 2 ;;
  esac
done
log() { printf 'aerial-prune-cache: %s\n' "$*"; }
fmt_kb() { awk -v k="$1" 'BEGIN{if(k>=1048576)printf"%.1f GiB",k/1048576;else if(k>=1024)printf"%.1f MiB",k/1024;else printf"%d KiB",k}'; }
dir_kb() { [[ -e "$1" ]] || { echo 0; return 0; }; local raw out; raw="$(du -sk -- "$1" 2>/dev/null || true)"; out="$(printf '%s\n' "$raw" | awk 'NR==1{print $1+0}')"; echo "${out:-0}"; }
fs_stats() { [[ -e "$1" ]] || { echo "0 0"; return 0; }; local raw out; raw="$(df -Pk -- "$1" 2>/dev/null || true)"; out="$(printf '%s\n' "$raw" | awk 'NR==2{sub(/%/,"",$5);print $5+0, $2+0}')"; echo "${out:-0 0}"; }
safe_rm() {
  local t="$1"; [[ -e "$t" || -L "$t" ]] || return 0; rm -rf -- "$t" 2>/dev/null && return 0; chmod u+w -- "${t%/*}" 2>/dev/null || true
  if [[ -d "$t" && ! -L "$t" ]]; then chmod -R u+w -- "$t" 2>/dev/null || true; else chmod u+w -- "$t" 2>/dev/null || true; fi; rm -rf -- "$t" 2>/dev/null || true
}
rm_empty_dirs() {
  [[ -d "$1" ]] || return 0; find "$1" -depth -mindepth 1 -type d -empty -exec rmdir -- {} + 2>/dev/null && return 0
  while IFS= read -r -d '' d; do chmod u+w -- "${d%/*}" "$d" 2>/dev/null || true; rmdir -- "$d" 2>/dev/null || true; done < <(find "$1" -depth -mindepth 1 -type d -empty -print0 2>/dev/null)
}
ensure_lock() { [[ -e "$1" ]] && return 0; : >>"$1" 2>/dev/null || return 1; [[ "${EUID:-$(id -u)}" -eq 0 ]] && chown --reference="$2" -- "$1" 2>/dev/null || true; }
purge_dir() { [[ -d "$1" ]] || return 0; local s="${2:-}" e; while IFS= read -r -d '' e; do [[ -n "$s" && "${e##*/}" == "$s" ]] && continue; safe_rm "$e"; done < <(find "$1" -mindepth 1 -maxdepth 1 -print0 2>/dev/null); }
file_has_proc_lock() {
  local f="$1" dev_hex ino dev maj min target; [[ -r /proc/locks && -e "$f" ]] || return 1
  read -r dev_hex ino < <(stat -c '%D %i' -- "$f" 2>/dev/null || true); [[ -n "${dev_hex:-}" && -n "${ino:-}" ]] || return 1
  dev=$(( 0x$dev_hex )); maj=$(( ((dev >> 8) & 0xfff) | ((dev >> 32) & 0xfffff000) )); min=$(( (dev & 0xff) | ((dev >> 12) & 0xffffff00) ))
  printf -v target '%02x:%02x:%s' "$maj" "$min" "$ino"; awk -v t="$target" '$6==t{f=1;exit} END{exit(f?0:1)}' /proc/locks
}
any_build_active() {
  local lock gc="$CACHE_DIR/bazel-repo-contents/gc_lock"
  if [[ -e "$gc" ]]; then file_has_proc_lock "$gc" && return 0; ( exec 9>>"$gc" 2>/dev/null && flock -n 9 ) || return 0; fi
  [[ -d "$CACHE_DIR/bazel-slots" ]] || return 1
  while IFS= read -r -d '' lock; do ( exec 9>>"$lock" 2>/dev/null && flock -n 9 ) || return 0; done < <(find "$CACHE_DIR/bazel-slots" -mindepth 2 -maxdepth 2 -name 'slot-*.lock' -print0 2>/dev/null)
  return 1
}
repo_entry_mtime() {
  local e="$1" m=""
  if [[ -d "$e" && ! -L "$e" ]]; then m="$(find "$e" -name '*.recorded_inputs' -type f -printf '%Ts\n' 2>/dev/null | awk '$1+0>x{x=$1+0} END{if(x>0)print x}')"; fi
  [[ -n "$m" ]] && { echo "$m"; return 0; }; stat -c '%Y' -- "$e" 2>/dev/null || true
}
prune_repo_contents() {
  local rc="$1" days="$2" max_kb="$3" cutoff cur_kb e m rec sz; [[ -d "$rc" ]] || return 0; cutoff=$(( $(date +%s) - days * 86400 ))
  while IFS= read -r -d '' e; do [[ "${e##*/}" == "gc_lock" ]] && continue; m="$(repo_entry_mtime "$e")"; [[ "$m" =~ ^[0-9]+$ && "$m" -lt "$cutoff" ]] && safe_rm "$e"; done < <(find "$rc" -mindepth 1 -maxdepth 1 -print0 2>/dev/null)
  cur_kb="$(dir_kb "$rc")"; [[ "$cur_kb" -le "$max_kb" ]] && return 0
  while IFS= read -r -d '' rec; do [[ "$cur_kb" -le "$max_kb" ]] && break; e="${rec#*$'\t'}"; [[ -n "$e" && "${e##*/}" != "gc_lock" ]] || continue; sz="$(dir_kb "$e")"; safe_rm "$e"; [[ ! -e "$e" && ! -L "$e" ]] && cur_kb=$(( cur_kb > sz ? cur_kb - sz : 0 )); done < <(while IFS= read -r -d '' e; do [[ "${e##*/}" == "gc_lock" ]] && continue; m="$(repo_entry_mtime "$e")"; [[ "$m" =~ ^[0-9]+$ ]] && printf '%s\t%s\0' "$m" "$e"; done < <(find "$rc" -mindepth 1 -maxdepth 1 -print0 2>/dev/null) | LC_ALL=C sort -z -n)
}
prune_files() {
  local dir="$1" days="$2" max_kb="$3" cutoff cur_kb rec m rest sz f; [[ -d "$dir" ]] || return 0; cutoff=$(( $(date +%s) - days * 86400 ))
  while IFS= read -r -d '' rec; do m="${rec%%$'\t'*}"; f="${rec#*$'\t'}"; [[ -n "$f" && "$m" =~ ^[0-9]+$ && "$m" -lt "$cutoff" ]] && safe_rm "$f"; done < <(find "$dir" -type f -printf '%Ts\t%p\0' 2>/dev/null)
  cur_kb="$(dir_kb "$dir")"
  if [[ "$cur_kb" -gt "$max_kb" ]]; then
    while IFS= read -r -d '' rec; do [[ "$cur_kb" -le "$max_kb" ]] && break; rest="${rec#*$'\t'}"; sz="${rest%%$'\t'*}"; f="${rest#*$'\t'}"; [[ -n "$f" ]] || continue; safe_rm "$f"; [[ ! -e "$f" && ! -L "$f" ]] && cur_kb=$(( cur_kb > sz ? cur_kb - sz : 0 )); done < <(find "$dir" -type f -printf '%Ts\t%k\t%p\0' 2>/dev/null | LC_ALL=C sort -z -n)
  fi; rm_empty_dirs "$dir"
}
prune_gomodcache() {
  local mod="$CACHE_DIR/go/pkg/mod" days="$1" cutoff newest cur_kb; [[ -d "$mod" ]] || return 0; cutoff=$(( $(date +%s) - days * 86400 )); cur_kb="$(dir_kb "$mod")"
  newest="$(find "$mod" -type f -printf '%Ts\n' 2>/dev/null | awk '$1+0>x{x=$1+0} END{print x+0}')"
  if [[ "$cur_kb" -gt "$GO_PKG_MAX_KB" || ( "$newest" -gt 0 && "$newest" -lt "$cutoff" ) ]]; then log "clearing go module cache atomically (size=$(fmt_kb "$cur_kb"))"; safe_rm "$mod"; fi
}
prune_slots() {
  local days="$1" emerg="$2" root="$CACHE_DIR/bazel-slots" cutoff scope slot lock existed newest m p; [[ -d "$root" ]] || return 0; cutoff=$(( $(date +%s) - days * 86400 ))
  while IFS= read -r -d '' scope; do while IFS= read -r -d '' slot; do
    [[ "${slot##*/}" == *.lock || "${slot##*/}" == *.last-ws || ! -d "$slot" || -L "$slot" ]] && continue; lock="${slot}.lock"; existed=0; [[ -e "$lock" ]] && existed=1
    ( ensure_lock "$lock" "$scope" || exit 0; exec 9>>"$lock" 2>/dev/null || { log "skip slot (cannot open lock): $slot"; exit 0; }; flock -n 9 || { log "skip locked slot: $slot"; exit 0; }
      if [[ "$emerg" -eq 0 ]]; then m="$(stat -c '%Y' -- "$slot" 2>/dev/null || true)"; [[ "$m" =~ ^[0-9]+$ ]] || exit 0; newest="$m"; local -a mp=(); [[ "$existed" -eq 1 ]] && mp+=("$lock"); [[ -e "${slot}.last-ws" ]] && mp+=("${slot}.last-ws"); for p in "${mp[@]}"; do m="$(stat -c '%Y' -- "$p" 2>/dev/null || true)"; [[ "$m" =~ ^[0-9]+$ && "$m" -gt "$newest" ]] && newest="$m"; done; [[ "$newest" -ge "$cutoff" ]] && exit 0; fi; safe_rm "$slot" )
  done < <(find "$scope" -mindepth 1 -maxdepth 1 -name 'slot-*' -print0 2>/dev/null); done < <(find "$root" -mindepth 1 -maxdepth 1 -type d -print0 2>/dev/null)
}
prune_repo_caches() {
  local days="$1" emerg="$2" rc="$CACHE_DIR/bazel-repo-contents" rx="$CACHE_DIR/bazel-repo-cache"
  if [[ -d "$rc" ]]; then
    ( ensure_lock "$rc/gc_lock" "$rc" || exit 0; file_has_proc_lock "$rc/gc_lock" && { log "skip locked bazel-repo-contents and bazel-repo-cache (POSIX/flock)"; exit 0; }; exec 9>>"$rc/gc_lock" 2>/dev/null || { log "skip bazel-repo-contents (cannot open gc_lock)"; exit 0; }; flock -n 9 || { log "skip locked bazel-repo-contents and bazel-repo-cache"; exit 0; }
      if [[ "$emerg" -eq 1 ]]; then purge_dir "$rc" gc_lock; purge_dir "$rx"; else prune_repo_contents "$rc" "$days" "$REPO_CONTENTS_MAX_KB"; prune_files "$rx" "$days" "$REPO_CACHE_MAX_KB"; fi ) # repo-contents before repo-cache (hardlinks)
  elif [[ -d "$rx" ]]; then if [[ "$emerg" -eq 1 ]]; then purge_dir "$rx"; else prune_files "$rx" "$days" "$REPO_CACHE_MAX_KB"; fi; fi
}
prune_images() { [[ -x "$K3S_BIN" ]] && { "$K3S_BIN" crictl rmi --prune >/dev/null 2>&1 || log "crictl image prune skipped (k3s unavailable or stopped)"; } || true; }
read -r root_pct _ < <(fs_stats "$ROOT_DIR")
if [[ ! -d "$CACHE_DIR" ]]; then read -r state_pct _ < <(fs_stats "$STATE_DIR"); log "cache dir missing ($CACHE_DIR); skipping cache prune"; [[ "$root_pct" -gt "$EMERGENCY_THRESHOLD" || "$state_pct" -gt "$EMERGENCY_THRESHOLD" || "$MODE" == "pre-rollout" ]] && prune_images; exit 0; fi
read -r cache_pct cache_total_kb < <(fs_stats "$CACHE_DIR"); before_kb="$(dir_kb "$CACHE_DIR")"; cache_emerg=0
if [[ "$cache_pct" -gt "$EMERGENCY_THRESHOLD" ]]; then
  if [[ "$cache_total_kb" -gt 0 && $(( before_kb * 100 )) -ge $(( cache_total_kb * CACHE_MIN_SHARE_PCT )) ]]; then cache_emerg=1; else log "cache fs above ${EMERGENCY_THRESHOLD}% but cache share below ${CACHE_MIN_SHARE_PCT}%; skipping emergency purge"; prune_images; fi
elif [[ "$root_pct" -gt "$EMERGENCY_THRESHOLD" ]]; then log "root fs at ${root_pct}% (separate from cache fs ${cache_pct}%); pruning images only"; prune_images; fi
if [[ "$cache_emerg" -eq 1 ]]; then
  log "emergency mode (cache_fs=${cache_pct}%, threshold=${EMERGENCY_THRESHOLD}%)"; prune_slots 0 1; prune_images
  if any_build_active; then log "deferring shared cache emergency purge (active build detected)"; else prune_repo_caches 0 1; safe_rm "$CACHE_DIR/go/pkg/mod"; while IFS= read -r -d '' e; do case "${e##*/}" in bazel-slots|bazel-repo-contents|bazel-repo-cache|go) continue ;; esac; if [[ -d "$e" && ! -L "$e" ]]; then purge_dir "$e"; else safe_rm "$e"; fi; done < <(find "$CACHE_DIR" -mindepth 1 -maxdepth 1 -print0 2>/dev/null); fi
else
  s_days=3; c_days=7; [[ "$MODE" == "pre-rollout" ]] && { s_days=1; c_days=1; }; prune_slots "$s_days" 0
  if any_build_active; then log "skipping shared cache prune (active build detected)"; else prune_repo_caches "$c_days" 0; prune_files "$CACHE_DIR/go-build" "$c_days" "$GO_BUILD_MAX_KB"; prune_gomodcache "$c_days"; fi; [[ "$MODE" == "pre-rollout" ]] && prune_images
fi
after_kb="$(dir_kb "$CACHE_DIR")"; reclaimed_kb=$(( before_kb > after_kb ? before_kb - after_kb : 0 ))
log "mode=${MODE} emergency=${cache_emerg} reclaimed=$(fmt_kb "$reclaimed_kb") (before=$(fmt_kb "$before_kb") after=$(fmt_kb "$after_kb"))"
