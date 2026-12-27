#!/usr/bin/env bash
set -euo pipefail
# Install idempotent local first-boot bootstrap, data disk mount, and cache pruner units.
provision_local_image() {
  install -d -m 0755 /var/lib/aerial
  install -m 0755 /dev/stdin /usr/local/bin/aerial-first-boot.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; node_registered=0
for _ in $(seq 1 90); do /usr/local/bin/k3s kubectl get nodes --no-headers 2>/dev/null | grep -q . && { node_registered=1; break; }; sleep 2; done
[ "$node_registered" -eq 1 ] || { echo "aerial-first-boot: timed out waiting for k3s node registration" >&2; exit 1; }
/usr/local/bin/k3s kubectl wait --for=condition=Ready node --all --timeout=300s
/usr/local/bin/k3s kubectl get namespace flux-system >/dev/null 2>&1 || /usr/local/bin/k3s kubectl apply --server-side -f /opt/aerial/bootstrap/flux-install.yaml
umask 077; printf 'http://127.0.0.1:30090/setup\n' > /var/lib/aerial/setup-wizard-url.txt; chmod 0600 /var/lib/aerial/setup-wizard-url.txt
/usr/local/bin/k3s kubectl get configmap setup-wizard-env -n default >/dev/null 2>&1 || /usr/local/bin/k3s kubectl create configmap setup-wizard-env -n default --from-literal=GATEWAY_PORT=30080
[[ -n "$(/usr/local/bin/k3s kubectl get configmap setup-wizard-env -n default -o jsonpath='{.data.GATEWAY_PORT}' 2>/dev/null || true)" ]] || /usr/local/bin/k3s kubectl patch configmap setup-wizard-env -n default --type=merge -p '{"data":{"GATEWAY_PORT":"30080"}}'
/usr/local/bin/k3s kubectl get deployment setup-wizard -n default >/dev/null 2>&1 || /usr/local/bin/k3s kubectl apply -f /opt/aerial/bootstrap/setup-wizard.yaml
if [[ -f /opt/aerial/bootstrap/preboot-flux.yaml && ! -e /run/aerial-skip-preboot-infra ]]; then /usr/local/bin/k3s kubectl wait --for=condition=Established crd/gitrepositories.source.toolkit.fluxcd.io crd/kustomizations.kustomize.toolkit.fluxcd.io --timeout=120s; /usr/local/bin/k3s kubectl apply --server-side -f /opt/aerial/bootstrap/preboot-flux.yaml; fi
EOF
  install -m 0755 /dev/stdin /usr/local/bin/aerial-mount-data.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
DATA_MNT="/mnt/lima-aerial-data"
if ! mountpoint -q "$DATA_MNT"; then if blkid -L lima-aerial-data >/dev/null 2>&1 || compgen -G "/dev/disk/by-id/virtio-lima-aerial-data*" >/dev/null; then echo "aerial-mount-data: Lima data disk is attached but $DATA_MNT is not mounted" >&2; exit 1; fi; exit 0; fi
mkdir -p "$DATA_MNT/aerial" "$DATA_MNT/k3s-server" "$DATA_MNT/k3s-storage" "$DATA_MNT/k3s-node"
install -d -m 0755 -o 1000 -g 1000 "$DATA_MNT/aerial/brain-data" "$DATA_MNT/aerial/ci-cache" "$DATA_MNT/aerial/codex-auth"
[[ -e "$DATA_MNT/.migrated-v1" || -e "$DATA_MNT/.initialized-v1" ]] || touch "$DATA_MNT/.initialized-v1"
bind_dir() { mkdir -p "$2"; mountpoint -q "$2" || mount --bind "$1" "$2"; }
bind_dir "$DATA_MNT/aerial" /var/lib/aerial; bind_dir "$DATA_MNT/k3s-server" /var/lib/rancher/k3s/server; bind_dir "$DATA_MNT/k3s-storage" /var/lib/rancher/k3s/storage; bind_dir "$DATA_MNT/k3s-node" /etc/rancher/node
EOF
  install -m 0755 /dev/stdin /usr/local/bin/aerial-prune-cache.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
CACHE_DIR="${AERIAL_CACHE_DIR:-/var/lib/aerial/ci-cache}" STATE_DIR="${AERIAL_STATE_DIR:-/var/lib/aerial}" ROOT_DIR="${AERIAL_ROOT_DIR:-/}" K3S_BIN="${AERIAL_K3S_BIN:-/usr/local/bin/k3s}" EMERGENCY_THRESHOLD="${AERIAL_EMERGENCY_THRESHOLD:-80}"
REPO_CONTENTS_MAX_KB=2621440 REPO_CACHE_MAX_KB=1572864 GO_BUILD_MAX_KB=1572864 GO_PKG_MAX_KB=1572864 MODE="normal"
for arg in "$@"; do case "$arg" in --pre-rollout) MODE="pre-rollout";; --help|-h) echo "Usage: aerial-prune-cache.sh [--pre-rollout]"; exit 0;; *) echo "aerial-prune-cache: unknown argument: $arg" >&2; exit 2;; esac; done
log() { printf 'aerial-prune-cache: %s\n' "$*"; }; fmt_kb() { awk -v k="$1" 'BEGIN{if(k>=1048576)printf"%.1f GiB",k/1048576;else if(k>=1024)printf"%.1f MiB",k/1024;else printf"%d KiB",k}'; }
dir_kb() { [[ -e "$1" ]] || { echo 0; return 0; }; du -sk -- "$1" 2>/dev/null | awk 'NR==1{print $1+0}' || echo 0; }; disk_pct() { [[ -e "$1" ]] || { echo 0; return 0; }; df -P -- "$1" 2>/dev/null | awk 'NR==2{sub(/%/,"",$5);print $5+0}' || echo 0; }
safe_rm() { local t="$1"; [[ -e "$t" || -L "$t" ]] || return 0; rm -rf -- "$t" 2>/dev/null && return 0; chmod u+w -- "${t%/*}" 2>/dev/null || true; if [[ -d "$t" && ! -L "$t" ]]; then chmod -R u+w -- "$t" 2>/dev/null || true; else chmod u+w -- "$t" 2>/dev/null || true; fi; rm -rf -- "$t" 2>/dev/null || true; }
rm_empty_dirs() { [[ -d "$1" ]] || return 0; find "$1" -depth -mindepth 1 -type d -empty -exec rmdir -- {} + 2>/dev/null && return 0; while IFS= read -r -d '' d; do chmod u+w -- "${d%/*}" "$d" 2>/dev/null || true; rmdir -- "$d" 2>/dev/null || true; done < <(find "$1" -depth -mindepth 1 -type d -empty -print0 2>/dev/null); }
ensure_lock() { [[ -e "$1" ]] && return 0; : >>"$1" 2>/dev/null || return 1; [[ "${EUID:-$(id -u)}" -eq 0 ]] && chown --reference="$2" -- "$1" 2>/dev/null || true; }
purge_dir() { [[ -d "$1" ]] || return 0; local skip="${2:-}" e; while IFS= read -r -d '' e; do [[ -n "$skip" && "${e##*/}" == "$skip" ]] && continue; safe_rm "$e"; done < <(find "$1" -mindepth 1 -maxdepth 1 -print0 2>/dev/null); }
prune_path() {
  local dir="$1" days="$2" max_kb="$3" kind="$4" skip="${5:-}" cutoff cur_kb rec m rest sz p; local -a fargs
  [[ -d "$dir" ]] || return 0; cutoff=$(( $(date +%s) - days * 86400 )); if [[ "$kind" == "entries" ]]; then fargs=(-mindepth 1 -maxdepth 1); else fargs=(-type f); fi
  while IFS= read -r -d '' rec; do m="${rec%%$'\t'*}"; p="${rec#*$'\t'}"; [[ -n "$p" && "$m" =~ ^[0-9]+$ ]] || continue; [[ -n "$skip" && "${p##*/}" == "$skip" ]] && continue; [[ "$m" -lt "$cutoff" ]] && safe_rm "$p"; done < <(find "$dir" "${fargs[@]}" -printf '%Ts\t%p\0' 2>/dev/null)
  cur_kb="$(dir_kb "$dir")"; [[ "$cur_kb" -le "$max_kb" ]] && { [[ "$kind" == "files" ]] && rm_empty_dirs "$dir"; return 0; }
  while IFS= read -r -d '' rec; do [[ "$cur_kb" -le "$max_kb" ]] && break; rest="${rec#*$'\t'}"; sz="${rest%%$'\t'*}"; p="${rest#*$'\t'}"; [[ -n "$p" ]] || continue; [[ -n "$skip" && "${p##*/}" == "$skip" ]] && continue; [[ "$kind" == "entries" ]] && sz="$(dir_kb "$p")"; safe_rm "$p"; if [[ ! -e "$p" && ! -L "$p" ]]; then cur_kb=$(( cur_kb > sz ? cur_kb - sz : 0 )); fi; done < <(find "$dir" "${fargs[@]}" -printf '%Ts\t%k\t%p\0' 2>/dev/null | LC_ALL=C sort -z -n); [[ "$kind" == "files" ]] && rm_empty_dirs "$dir" || true
}
prune_slots() {
  local days="$1" emerg="$2" root="$CACHE_DIR/bazel-slots" cutoff scope slot lock existed newest m p; [[ -d "$root" ]] || return 0; cutoff=$(( $(date +%s) - days * 86400 ))
  while IFS= read -r -d '' scope; do while IFS= read -r -d '' slot; do
    [[ "${slot##*/}" == *.lock || "${slot##*/}" == *.last-ws || ! -d "$slot" || -L "$slot" ]] && continue; lock="${slot}.lock"; existed=0; [[ -e "$lock" ]] && existed=1
    ( ensure_lock "$lock" "$scope" || exit 0; exec 9>>"$lock" 2>/dev/null || { log "skip slot (cannot open lock): $slot"; exit 0; }; flock -n 9 || { log "skip locked slot: $slot"; exit 0; }
      if [[ "$emerg" -eq 0 ]]; then m="$(stat -c '%Y' -- "$slot" 2>/dev/null || true)"; [[ "$m" =~ ^[0-9]+$ ]] || exit 0; newest="$m"; local -a mpaths=(); [[ "$existed" -eq 1 ]] && mpaths+=("$lock"); [[ -e "${slot}.last-ws" ]] && mpaths+=("${slot}.last-ws"); for p in "${mpaths[@]}"; do m="$(stat -c '%Y' -- "$p" 2>/dev/null || true)"; [[ "$m" =~ ^[0-9]+$ && "$m" -gt "$newest" ]] && newest="$m"; done; [[ "$newest" -ge "$cutoff" ]] && exit 0; fi; safe_rm "$slot" )
  done < <(find "$scope" -mindepth 1 -maxdepth 1 -name 'slot-*' -print0 2>/dev/null); done < <(find "$root" -mindepth 1 -maxdepth 1 -type d -print0 2>/dev/null)
}
prune_repo_caches() {
  local days="$1" emerg="$2" rc="$CACHE_DIR/bazel-repo-contents" rx="$CACHE_DIR/bazel-repo-cache"
  if [[ -d "$rc" ]]; then ( ensure_lock "$rc/gc_lock" "$rc" || exit 0; exec 9>>"$rc/gc_lock" 2>/dev/null || { log "skip bazel-repo-contents (cannot open gc_lock)"; exit 0; }; flock -n 9 || { log "skip locked bazel-repo-contents and bazel-repo-cache"; exit 0; }; if [[ "$emerg" -eq 1 ]]; then purge_dir "$rc" gc_lock; purge_dir "$rx"; else prune_path "$rc" "$days" "$REPO_CONTENTS_MAX_KB" entries gc_lock; prune_path "$rx" "$days" "$REPO_CACHE_MAX_KB" files; fi ) # repo-contents before repo-cache (hardlinks)
  elif [[ -d "$rx" ]]; then if [[ "$emerg" -eq 1 ]]; then purge_dir "$rx"; else prune_path "$rx" "$days" "$REPO_CACHE_MAX_KB" files; fi; fi
}
prune_images() { [[ -x "$K3S_BIN" ]] && { "$K3S_BIN" crictl rmi --prune >/dev/null 2>&1 || log "crictl image prune skipped (k3s unavailable or stopped)"; } || true; }
root_pct="$(disk_pct "$ROOT_DIR")"; state_pct="$(disk_pct "$STATE_DIR")"; emerg=0; [[ "$root_pct" -gt "$EMERGENCY_THRESHOLD" || "$state_pct" -gt "$EMERGENCY_THRESHOLD" ]] && emerg=1
if [[ ! -d "$CACHE_DIR" ]]; then log "cache dir missing ($CACHE_DIR); skipping cache prune"; [[ "$emerg" -eq 1 || "$MODE" == "pre-rollout" ]] && prune_images; exit 0; fi
before_kb="$(dir_kb "$CACHE_DIR")"
if [[ "$emerg" -eq 1 ]]; then
  log "emergency mode (root=${root_pct}%, state=${state_pct}%, threshold=${EMERGENCY_THRESHOLD}%)"; prune_slots 0 1; prune_repo_caches 0 1
  while IFS= read -r -d '' e; do case "${e##*/}" in bazel-slots|bazel-repo-contents|bazel-repo-cache) continue;; esac; if [[ -d "$e" && ! -L "$e" ]]; then purge_dir "$e"; else safe_rm "$e"; fi; done < <(find "$CACHE_DIR" -mindepth 1 -maxdepth 1 -print0 2>/dev/null); prune_images
else
  s_days=3; c_days=7; [[ "$MODE" == "pre-rollout" ]] && { s_days=1; c_days=1; }; prune_slots "$s_days" 0; prune_repo_caches "$c_days" 0
  prune_path "$CACHE_DIR/go-build" "$c_days" "$GO_BUILD_MAX_KB" files; prune_path "$CACHE_DIR/go/pkg" "$c_days" "$GO_PKG_MAX_KB" files; [[ "$MODE" == "pre-rollout" ]] && prune_images
fi
after_kb="$(dir_kb "$CACHE_DIR")"; reclaimed_kb=$(( before_kb > after_kb ? before_kb - after_kb : 0 ))
log "mode=${MODE} emergency=${emerg} reclaimed=$(fmt_kb "$reclaimed_kb") (before=$(fmt_kb "$before_kb") after=$(fmt_kb "$after_kb"))"
EOF
  printf '[Unit]\nDescription=Aerial local VM first-boot Flux and Setup Wizard bootstrap\nAfter=k3s.service\nWants=k3s.service\n[Service]\nType=simple\nRemainAfterExit=yes\nExecStart=/usr/local/bin/aerial-first-boot.sh\n[Install]\nWantedBy=k3s.service\n' > /etc/systemd/system/aerial-first-boot.service
  printf '[Unit]\nDescription=Aerial persistent data disk bind mount\nConditionVirtualization=!wsl\nAfter=cloud-final.service\nWants=cloud-final.service\nBefore=k3s.service\n[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/usr/local/bin/aerial-mount-data.sh\n[Install]\nRequiredBy=k3s.service\n' > /etc/systemd/system/aerial-data-mount.service
  printf '[Unit]\nDescription=Aerial local VM cache pruner\nConditionPathExists=/var/lib/aerial/ci-cache\n[Service]\nType=oneshot\nExecStart=/usr/local/bin/aerial-prune-cache.sh\n' > /etc/systemd/system/aerial-prune-cache.service
  printf '[Unit]\nDescription=Hourly Aerial local VM cache pruning\n[Timer]\nOnBootSec=10m\nOnUnitActiveSec=1h\nPersistent=true\n[Install]\nWantedBy=timers.target\n' > /etc/systemd/system/aerial-prune-cache.timer
  printf '[boot]\nsystemd=true\n' > /etc/wsl.conf; chmod 0644 /etc/wsl.conf
  for svc in cloud-init-local.service cloud-init.service cloud-config.service cloud-final.service systemd-remount-fs.service; do install -d -m 0755 "/etc/systemd/system/${svc}.d"; printf '[Unit]\nConditionVirtualization=!wsl\n' > "/etc/systemd/system/${svc}.d/no-wsl.conf"; chmod 0644 "/etc/systemd/system/${svc}.d/no-wsl.conf"; done
  printf '[Unit]\nDescription=Aerial local gateway socket proxy for WSL2\nConditionVirtualization=wsl\n[Socket]\nListenStream=30080\n[Install]\nWantedBy=sockets.target\n' > /etc/systemd/system/aerial-gateway-proxy.socket
  printf '[Unit]\nDescription=Aerial local gateway proxy for WSL2\nConditionVirtualization=wsl\nRequires=aerial-gateway-proxy.socket\nAfter=aerial-gateway-proxy.socket network-online.target\n[Service]\nExecStart=/usr/lib/systemd/systemd-socket-proxyd 127.0.0.1:80\n' > /etc/systemd/system/aerial-gateway-proxy.service
  printf '[Unit]\nDescription=Aerial setup wizard socket listener for WSL2\nConditionVirtualization=wsl\n[Socket]\nListenStream=0.0.0.0:30090\nAccept=yes\n[Install]\nWantedBy=sockets.target\n' > /etc/systemd/system/aerial-setup-wizard-proxy.socket
  printf '[Unit]\nDescription=Aerial setup wizard dummy socket handler for WSL2\nConditionVirtualization=wsl\nStartLimitIntervalSec=0\n[Service]\nExecStart=/bin/true\n' > /etc/systemd/system/aerial-setup-wizard-proxy@.service
  printf '[Unit]\nDescription=Start k3s after multi-user.target\nAfter=multi-user.target\nWants=k3s.service\n[Service]\nType=oneshot\nExecStart=/bin/true\n' > /etc/systemd/system/aerial-k3s-start.service
  printf '[Unit]\nDescription=Trigger k3s startup after multi-user.target\n[Timer]\nOnActiveSec=0\nAccuracySec=1s\n[Install]\nWantedBy=timers.target\n' > /etc/systemd/system/aerial-k3s-start.timer
  chmod 0644 /etc/systemd/system/aerial-first-boot.service /etc/systemd/system/aerial-data-mount.service /etc/systemd/system/aerial-prune-cache.service /etc/systemd/system/aerial-prune-cache.timer /etc/systemd/system/aerial-gateway-proxy.socket /etc/systemd/system/aerial-gateway-proxy.service /etc/systemd/system/aerial-setup-wizard-proxy.socket /etc/systemd/system/aerial-setup-wizard-proxy@.service /etc/systemd/system/aerial-k3s-start.service /etc/systemd/system/aerial-k3s-start.timer; systemctl disable k3s.service; systemctl enable aerial-first-boot.service aerial-data-mount.service aerial-k3s-start.timer aerial-prune-cache.timer aerial-gateway-proxy.socket aerial-setup-wizard-proxy.socket
  passwd -l ubuntu >/dev/null 2>&1 || true; truncate -s 0 /etc/machine-id; rm -f /var/lib/dbus/machine-id; echo "[aerial-packer] Local VM image provisioning complete."
}
provision_local_image "$@"
