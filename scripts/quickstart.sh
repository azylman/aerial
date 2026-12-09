#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat << 'EOF'
Usage: quickstart.sh [-h | --help]
Bootstrap an Aerial cluster on a single-node k3s host from scratch.
Installs k3s and the Flux CLI if missing, deploys the First-Boot Setup Wizard
from k8s/bootstrap/ on NodePort 30090, and prints its direct URL (with a
kubectl port-forward fallback for firewalled cloud VMs).
EOF
}

for a in "$@"; do case "$a" in -h|--help) usage; exit 0;; --web) ;; esac; done
KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}"; export KUBECONFIG
ensure_kubeconfig_readable() { if [ "$(id -u)" -ne 0 ] && [ -e "$KUBECONFIG" ] && [ ! -r "$KUBECONFIG" ] && command -v sudo >/dev/null 2>&1; then sudo chown "$(id -u):$(id -g)" "$KUBECONFIG"; fi; }
install_k3s_if_missing() {
  if ! command -v k3s >/dev/null 2>&1; then
    echo "k3s not found. Installing single-node k3s..."; mkdir -p "$(dirname "$KUBECONFIG")"
    kubelet_conf_dir="/var/lib/rancher/k3s/agent/etc/kubelet.conf.d"; kubelet_conf=$'apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nserializeImagePulls: false\nmaxParallelImagePulls: 5\n'
    if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then sudo install -d -m 0755 "$kubelet_conf_dir"; printf '%s' "$kubelet_conf" | sudo tee "$kubelet_conf_dir/10-parallel-pulls.conf" >/dev/null; else install -d -m 0755 "$kubelet_conf_dir"; printf '%s' "$kubelet_conf" > "$kubelet_conf_dir/10-parallel-pulls.conf"; fi
    curl -sfL "https://get.k3s.io" | sh -s - --disable traefik --write-kubeconfig "$KUBECONFIG" --write-kubeconfig-mode 600
    ensure_kubeconfig_readable; echo "Waiting for k3s API server readiness..."; k3s_ready=0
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
  if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then sudo install -d -o 1000 -g 1000 -m 0755 /var/lib/aerial/brain-data /var/lib/aerial/ci-cache /var/lib/aerial/codex-auth; else install -d -o 1000 -g 1000 -m 0755 /var/lib/aerial/brain-data /var/lib/aerial/ci-cache /var/lib/aerial/codex-auth; fi
}
SCRIPT_SRC="${BASH_SOURCE[0]:-}"; LOCAL_BOOTSTRAP_DIR=""
[ -n "$SCRIPT_SRC" ] && [ -d "$(cd "$(dirname "$SCRIPT_SRC")" && pwd)/../k8s/bootstrap" ] && LOCAL_BOOTSTRAP_DIR="$(cd "$(dirname "$SCRIPT_SRC")" && pwd)/../k8s/bootstrap"
BOOTSTRAP_REF="${AERIAL_BOOTSTRAP_MANIFESTS:-${LOCAL_BOOTSTRAP_DIR:-https://raw.githubusercontent.com/azylman/aerial/main/k8s/bootstrap/setup-wizard.yaml}}"
install_k3s_if_missing; install_flux_and_dirs; flux install
echo "Deploying First-Boot Setup Wizard from $BOOTSTRAP_REF..."
if [ -d "$BOOTSTRAP_REF" ]; then kubectl apply -k "$BOOTSTRAP_REF"; else kubectl apply -f "$BOOTSTRAP_REF"; fi
kubectl rollout status deployment/setup-wizard -n default --timeout="${AERIAL_WAIT_TIMEOUT:-5m}"
host_ip=""
if command -v hostname >/dev/null 2>&1; then
  host_ip="$(hostname -I 2>/dev/null | awk '{for (i=1; i<=NF; i++) if ($i ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ && $i !~ /^127\./) { print $i; exit }}' || true)"
fi
host_ip="${host_ip:-localhost}"
echo "Setup Wizard is ready. Open http://${host_ip}:30090"
if [ "$host_ip" != "localhost" ]; then
  echo "  (or http://localhost:30090 if running locally)"
fi
echo "  Fallback for firewalled cloud VMs: kubectl port-forward -n default svc/setup-wizard 8090:8090 (then http://localhost:8090)"
