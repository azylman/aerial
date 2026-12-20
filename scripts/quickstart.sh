#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat << 'EOF'
Usage: quickstart.sh [-h | --help]
Bootstrap a single-node k3s (>= 1.35) Aerial host with AppArmor/inotify sysctls,
containerd discard_unpacked_layers, Flux CLI, and the Setup Wizard on :30090.
EOF
}

for a in "$@"; do case "$a" in -h|--help) usage; exit 0;; esac; done
KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}"; export KUBECONFIG
AERIAL_SYSCTL_DIR="${AERIAL_SYSCTL_DIR:-/etc/sysctl.d}"; AERIAL_K3S_AGENT_DIR="${AERIAL_K3S_AGENT_DIR:-/var/lib/rancher/k3s/agent}"
AERIAL_DATA_DIR="${AERIAL_DATA_DIR:-/var/lib/aerial}"; AERIAL_MEMINFO_PATH="${AERIAL_MEMINFO_PATH:-/proc/meminfo}"; AERIAL_DISK_CHECK_PATH="${AERIAL_DISK_CHECK_PATH:-}"

run_root() { if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then sudo "$@"; else "$@"; fi; }
write_root_file() {
  local dest="$1" content="$2"; LAST_WRITE_CHANGED=0
  if [ -f "$dest" ] && printf '%s' "$content" | cmp -s - "$dest" 2>/dev/null; then return 0; fi
  run_root install -d -m 0755 "$(dirname "$dest")"
  if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then { printf '%s' "$content" | sudo tee "$dest" >/dev/null && sudo chmod 0644 "$dest"; } || return 1; else { printf '%s' "$content" > "$dest" && chmod 0644 "$dest"; } || return 1; fi
  LAST_WRITE_CHANGED=1
}
check_k3s_version() {
  local raw ver; raw="$(k3s --version 2>/dev/null || true)"
  ver="$(printf '%s\n' "$raw" | awk 'NR==1 { gsub(/^v/, "", $3); split($3, a, /[.+-]/); if (a[1] ~ /^[0-9]+$/ && a[2] ~ /^[0-9]+$/) printf "%s.%s", a[1], a[2] }')"
  if [[ ! "$ver" =~ ^[0-9]+\.[0-9]+$ ]] || [[ "$(printf '1.35\n%s\n' "$ver" | sort -V | head -n1)" != "1.35" ]]; then
    echo "ERROR: k3s ${ver:-unknown} is unsupported; ImageVolume requires k3s >= 1.35. Upgrade while preserving your install flags (quickstart: 'curl -sfL https://get.k3s.io | sh -s - --disable traefik --disable servicelb --disable helm-controller --write-kubeconfig \"${KUBECONFIG}\" --write-kubeconfig-mode 600') and re-run." >&2; exit 1
  fi
}
preflight_checks() {
  local os arch mem_kb disk_path avail_kb
  os="$(uname -s)"; [ "$os" = "Linux" ] || { echo "ERROR: Unsupported OS: ${os}. quickstart.sh requires Linux." >&2; exit 1; }
  arch="$(uname -m)"
  case "$arch" in x86_64|amd64|aarch64|arm64) ;; *) echo "ERROR: Unsupported architecture: ${arch}. Supported: x86_64/amd64, aarch64/arm64." >&2; exit 1 ;; esac
  if [ -r "$AERIAL_MEMINFO_PATH" ]; then
    mem_kb="$(awk '/^MemTotal:/ { print $2; exit }' "$AERIAL_MEMINFO_PATH" || true)"
    [[ "$mem_kb" =~ ^[0-9]+$ ]] && [ "$mem_kb" -lt 8388608 ] && echo "WARN: Detected <8 GiB RAM (${mem_kb} KiB); Aerial recommends >=8 GiB." >&2
  fi
  disk_path="${AERIAL_DISK_CHECK_PATH:-$([ -d /var/lib ] && echo /var/lib || echo /)}"
  if command -v df >/dev/null 2>&1; then
    avail_kb="$(df -Pk "$disk_path" 2>/dev/null | awk 'NR==2 { print $4; exit }' || true)"
    [[ "$avail_kb" =~ ^[0-9]+$ ]] && [ "$avail_kb" -lt 31457280 ] && echo "WARN: Detected <30 GiB free on ${disk_path} (${avail_kb} KiB); Aerial recommends >=30 GiB." >&2
  fi
  if command -v k3s >/dev/null 2>&1; then check_k3s_version; fi
}
apply_host_tuning() {
  local sysctl_bin="" f k3s_preexisting=0 dropin_changed=0
  command -v k3s >/dev/null 2>&1 && k3s_preexisting=1
  write_root_file "${AERIAL_SYSCTL_DIR}/99-apparmor-unconfined.conf" $'kernel.apparmor_restrict_unprivileged_unconfined = 0\n'
  write_root_file "${AERIAL_SYSCTL_DIR}/99-aerial-inotify.conf" $'fs.inotify.max_user_instances = 8192\nfs.inotify.max_user_watches = 524288\n'
  if command -v sysctl >/dev/null 2>&1; then sysctl_bin="$(command -v sysctl)"; elif [ -x /sbin/sysctl ]; then sysctl_bin="/sbin/sysctl"; elif [ -x /usr/sbin/sysctl ]; then sysctl_bin="/usr/sbin/sysctl"; fi
  if [ -n "$sysctl_bin" ]; then for f in "${AERIAL_SYSCTL_DIR}/99-apparmor-unconfined.conf" "${AERIAL_SYSCTL_DIR}/99-aerial-inotify.conf"; do run_root "$sysctl_bin" -p "$f" >/dev/null 2>&1 || true; done; fi
  write_root_file "${AERIAL_K3S_AGENT_DIR}/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml" $'[plugins.\'io.containerd.cri.v1.images\']\n  discard_unpacked_layers = true\n'; [ "$LAST_WRITE_CHANGED" -eq 1 ] && dropin_changed=1
  write_root_file "${AERIAL_K3S_AGENT_DIR}/etc/kubelet.conf.d/10-parallel-pulls.conf" $'apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nserializeImagePulls: false\nmaxParallelImagePulls: 5\n'; [ "$LAST_WRITE_CHANGED" -eq 1 ] && dropin_changed=1
  if [ "$k3s_preexisting" -eq 1 ] && [ "$dropin_changed" -eq 1 ]; then echo "NOTE: Updated k3s containerd/kubelet drop-ins; restart k3s (e.g. 'sudo systemctl restart k3s') for changes to take effect." >&2; fi
}
ensure_kubeconfig_readable() { if [ "$(id -u)" -ne 0 ] && [ -e "$KUBECONFIG" ] && [ ! -r "$KUBECONFIG" ] && command -v sudo >/dev/null 2>&1; then sudo chown "$(id -u):$(id -g)" "$KUBECONFIG"; fi; }
install_k3s_if_missing() {
  if ! command -v k3s >/dev/null 2>&1; then
    echo "k3s not found. Installing single-node k3s..."; mkdir -p "$(dirname "$KUBECONFIG")"
    curl -sfL "https://get.k3s.io" | sh -s - --disable traefik --disable servicelb --disable helm-controller --write-kubeconfig "$KUBECONFIG" --write-kubeconfig-mode 600
    check_k3s_version; ensure_kubeconfig_readable; echo "Waiting for k3s API server readiness..."; k3s_ready=0
    for ((i=1; i<=30; i++)); do kubectl get namespace default >/dev/null 2>&1 && { k3s_ready=1; break; }; sleep 1; done
    [ "$k3s_ready" -eq 1 ] || { echo "ERROR: Timed out waiting for k3s API server to become ready" >&2; exit 1; }
  fi
  ensure_kubeconfig_readable
}
install_flux_and_dirs() {
  if ! command -v flux >/dev/null 2>&1; then
    echo "Flux CLI not found. Installing flux..."
    if command -v sudo >/dev/null 2>&1 && [ "$(id -u)" -ne 0 ]; then curl -fsSL "https://fluxcd.io/install.sh" | sudo bash; else curl -fsSL "https://fluxcd.io/install.sh" | bash; fi
  fi
  run_root install -d -o 1000 -g 1000 -m 0755 "${AERIAL_DATA_DIR}/brain-data" "${AERIAL_DATA_DIR}/ci-cache" "${AERIAL_DATA_DIR}/codex-auth"
}
SCRIPT_SRC="${BASH_SOURCE[0]:-}"; LOCAL_BOOTSTRAP_DIR=""
[ -n "$SCRIPT_SRC" ] && [ -d "$(cd "$(dirname "$SCRIPT_SRC")" && pwd)/../k8s/bootstrap" ] && LOCAL_BOOTSTRAP_DIR="$(cd "$(dirname "$SCRIPT_SRC")" && pwd)/../k8s/bootstrap"
BOOTSTRAP_REF="${AERIAL_BOOTSTRAP_MANIFESTS:-${LOCAL_BOOTSTRAP_DIR:-https://raw.githubusercontent.com/azylman/aerial/main/k8s/bootstrap/setup-wizard.yaml}}"
PREBOOT_FLUX_REF="${AERIAL_PREBOOT_FLUX_MANIFEST:-}"
[ -z "$PREBOOT_FLUX_REF" ] && [ -d "$BOOTSTRAP_REF" ] && [ -f "${BOOTSTRAP_REF}/preboot-flux.yaml" ] && PREBOOT_FLUX_REF="${BOOTSTRAP_REF}/preboot-flux.yaml"
[ -z "$PREBOOT_FLUX_REF" ] && [ -z "${AERIAL_BOOTSTRAP_MANIFESTS:-}" ] && PREBOOT_FLUX_REF="https://raw.githubusercontent.com/azylman/aerial/main/k8s/bootstrap/preboot-flux.yaml"
preflight_checks; apply_host_tuning; install_k3s_if_missing; install_flux_and_dirs; flux install
echo "Deploying First-Boot Setup Wizard from $BOOTSTRAP_REF..."
if [ -d "$BOOTSTRAP_REF" ]; then kubectl apply -k "$BOOTSTRAP_REF"; else kubectl apply -f "$BOOTSTRAP_REF"; fi
if [ -n "$PREBOOT_FLUX_REF" ] && ! kubectl -n flux-system get kustomization aerial-infra >/dev/null 2>&1; then
  echo "Applying preboot Flux manifests from $PREBOOT_FLUX_REF..."; kubectl wait --for=condition=Established crd/gitrepositories.source.toolkit.fluxcd.io crd/kustomizations.kustomize.toolkit.fluxcd.io --timeout=120s; kubectl apply --server-side -f "$PREBOOT_FLUX_REF"
fi
kubectl rollout status deployment/setup-wizard -n default --timeout="${AERIAL_WAIT_TIMEOUT:-5m}"
is_private_or_cgnat_ipv4() { printf '%s\n' "$1" | awk '$0 ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ { split($0, o, "."); a = o[1]+0; b = o[2]+0; if (a == 10 || (a == 172 && b >= 16 && b <= 31) || (a == 192 && b == 168) || (a == 100 && b >= 64 && b <= 127)) { print $0; exit } }'; }
lan_ip=""
if command -v ip >/dev/null 2>&1; then route_ip="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i=1; i<=NF; i++) if ($i == "src") { print $(i+1); exit }}' || true)"; [ -n "$route_ip" ] && lan_ip="$(is_private_or_cgnat_ipv4 "$route_ip" || true)"; fi
if [ -z "$lan_ip" ] && command -v hostname >/dev/null 2>&1; then lan_ip="$(hostname -I 2>/dev/null | awk '{ for (i=1; i<=NF; i++) if ($i ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ && $i !~ /^10\.42\./ && $i !~ /^172\.17\./) { split($i, o, "."); a = o[1]+0; b = o[2]+0; if (a == 10 || (a == 172 && b >= 16 && b <= 31) || (a == 192 && b == 168) || (a == 100 && b >= 64 && b <= 127)) { print $i; exit } } }' || true)"; fi
ssh_user="${SUDO_USER:-${USER:-$(id -un 2>/dev/null || echo ubuntu)}}"
if [ -n "$lan_ip" ]; then
  printf 'Setup Wizard is ready. Open http://%s:30090/\n  (or http://localhost:30090/ if running locally)\n  SSH tunnel (use your SSH host/IP): ssh -L 30090:127.0.0.1:30090 %s@<host> (then http://localhost:30090/)\n  Fallback for firewalled cloud VMs: kubectl port-forward -n default svc/setup-wizard 8090:8090 (then http://localhost:8090/)\n' "$lan_ip" "$ssh_user"
else
  printf 'Setup Wizard is ready. No private LAN/Tailscale IP detected; forward locally and open:\n  SSH tunnel (use your SSH host/IP): ssh -L 30090:127.0.0.1:30090 %s@<host> (then http://localhost:30090/)\n  kubectl port-forward -n default svc/setup-wizard 8090:8090\n  http://localhost:8090/\n  (or http://localhost:30090/ directly on this host)\n' "$ssh_user"
fi
