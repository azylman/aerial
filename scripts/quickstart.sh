#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat << 'EOF'
Usage: quickstart.sh [-h | --help]
Bootstrap an Aerial cluster on a single-node k3s host from scratch.
Installs k3s and the Flux CLI if missing, generates a one-time setup token,
deploys the First-Boot Setup Wizard from k8s/bootstrap/ on NodePort 30090,
and prints the tokenized URL for a LAN/Tailscale IP (with a kubectl
port-forward fallback for firewalled cloud VMs).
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
ensure_setup_token() {
  if kubectl get secret setup-wizard-token -n default >/dev/null 2>&1; then
    setup_token="$(kubectl get secret setup-wizard-token -n default -o jsonpath='{.data.SETUP_TOKEN}' | base64 -d)"
    if [ -n "$setup_token" ]; then
      return 0
    fi
  fi
  if command -v openssl >/dev/null 2>&1; then
    setup_token="$(openssl rand -hex 32)"
  else
    setup_token="$(od -An -tx1 -N32 /dev/urandom | tr -d ' \n')"
  fi
  kubectl create secret generic setup-wizard-token -n default \
    --from-literal=SETUP_TOKEN="$setup_token" \
    --dry-run=client -o yaml | kubectl apply -f -
}
install_k3s_if_missing; install_flux_and_dirs; flux install
ensure_setup_token
echo "Deploying First-Boot Setup Wizard from $BOOTSTRAP_REF..."
if [ -d "$BOOTSTRAP_REF" ]; then kubectl apply -k "$BOOTSTRAP_REF"; else kubectl apply -f "$BOOTSTRAP_REF"; fi
kubectl rollout status deployment/setup-wizard -n default --timeout="${AERIAL_WAIT_TIMEOUT:-5m}"
is_private_or_cgnat_ipv4() {
  printf '%s\n' "$1" | awk '
    $0 ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ {
      split($0, o, ".")
      a = o[1]+0; b = o[2]+0
      if (a == 10 || (a == 172 && b >= 16 && b <= 31) || (a == 192 && b == 168) || (a == 100 && b >= 64 && b <= 127)) {
        print $0; exit
      }
    }'
}
lan_ip=""
if command -v ip >/dev/null 2>&1; then
  route_ip="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i=1; i<=NF; i++) if ($i == "src") { print $(i+1); exit }}' || true)"
  [ -n "$route_ip" ] && lan_ip="$(is_private_or_cgnat_ipv4 "$route_ip" || true)"
fi
if [ -z "$lan_ip" ] && command -v hostname >/dev/null 2>&1; then
  lan_ip="$(hostname -I 2>/dev/null | awk '{
    for (i=1; i<=NF; i++) {
      if ($i ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ && $i !~ /^10\.42\./ && $i !~ /^172\.17\./) {
        split($i, o, ".")
        a = o[1]+0; b = o[2]+0
        if (a == 10 || (a == 172 && b >= 16 && b <= 31) || (a == 192 && b == 168) || (a == 100 && b >= 64 && b <= 127)) {
          print $i; exit
        }
      }
    }
  }' || true)"
fi
if [ -n "$lan_ip" ]; then
  echo "Setup Wizard is ready. Open http://${lan_ip}:30090/?token=${setup_token}"
  echo "  (or http://localhost:30090/?token=${setup_token} if running locally)"
  echo "  Fallback for firewalled cloud VMs: kubectl port-forward -n default svc/setup-wizard 8090:8090 (then http://localhost:8090/?token=${setup_token})"
else
  echo "Setup Wizard is ready. No private LAN/Tailscale IP detected; forward locally and open:"
  echo "  kubectl port-forward -n default svc/setup-wizard 8090:8090"
  echo "  http://localhost:8090/?token=${setup_token}"
  echo "  (or http://localhost:30090/?token=${setup_token} directly on this host)"
fi
