#!/usr/bin/env bash
set -euo pipefail

export DEBIAN_FRONTEND=noninteractive
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml

PROJECT_ID="${project_id}"
IMAGE_REGISTRY="${image_registry}"
ENABLE_TAILSCALE="${enable_tailscale}"
TAILSCALE_SECRET_ID="${tailscale_secret_id}"
TAILSCALE_ACCEPT_ROUTES="${tailscale_accept_routes}"
CLOUDFLARE_SECRET_ID="${cloudflare_secret_id}"
CNPG_BACKUP_SECRET_ID="${cnpg_backup_secret_id}"
SETUP_WIZARD_ALLOWED_HOSTS="${setup_wizard_allowed_hosts}"

KUBELET_CONF_DIR="/var/lib/rancher/k3s/agent/etc/kubelet.conf.d"
CRED_PROVIDER_DIR="/var/lib/rancher/credentialprovider"
CRED_PROVIDER_BIN_DIR="$${CRED_PROVIDER_DIR}/bin"
CRED_PROVIDER_CONFIG="$${CRED_PROVIDER_DIR}/config.yaml"
BOOTSTRAP_MANIFEST="/opt/aerial/bootstrap/setup-wizard.yaml"
BOOTSTRAP_FALLBACK_URL="https://raw.githubusercontent.com/azylman/aerial/main/k8s/bootstrap/setup-wizard.yaml"
PREBOOT_FLUX_MANIFEST="/opt/aerial/bootstrap/preboot-flux.yaml"
PREBOOT_FLUX_FALLBACK_URL="https://raw.githubusercontent.com/azylman/aerial/main/k8s/bootstrap/preboot-flux.yaml"
FLUX_MANIFEST="/opt/aerial/bootstrap/flux-install.yaml"

log() {
  echo "[aerial-startup] $*"
}

curl_retry() {
  curl -fsSL --retry 6 --retry-delay 3 --retry-all-errors --connect-timeout 10 "$@"
}

fetch_secret() {
  local secret_id="$1"
  local access_token
  access_token="$(curl -fsSL -H 'Metadata-Flavor: Google' \
    'http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token' \
    | python3 -c 'import json, sys; print(json.load(sys.stdin)["access_token"])')"
  curl -fsSL -H "Authorization: Bearer $${access_token}" \
    "https://secretmanager.googleapis.com/v1/projects/$${PROJECT_ID}/secrets/$${secret_id}/versions/latest:access" \
    | python3 -c 'import base64, json, sys; print(base64.b64decode(json.load(sys.stdin)["payload"]["data"]).decode(), end="")'
}

log "Ensuring persistent data directories exist"
install -d -m 0755 -o 1000 -g 1000 \
  /var/lib/aerial \
  /var/lib/aerial/brain-data \
  /var/lib/aerial/ci-cache \
  /var/lib/aerial/codex-auth

log "Ensuring pod HTTP/HTTPS egress to GCE metadata server (169.254.169.254) is blocked in raw PREROUTING while preserving DNS (port 53) and host/kubelet access"
if [[ ! -f /etc/systemd/system/aerial-block-pod-imds.service ]]; then
  cat > /etc/systemd/system/aerial-block-pod-imds.service <<'EOF'
[Unit]
Description=Block Kubernetes pod HTTP/HTTPS access to GCE instance metadata server
After=network-online.target
Before=k3s.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh -c 'iptables -t raw -C PREROUTING -i cni0 -p tcp -m multiport --dports 80,443 -d 169.254.169.254/32 -j DROP 2>/dev/null || iptables -t raw -I PREROUTING 1 -i cni0 -p tcp -m multiport --dports 80,443 -d 169.254.169.254/32 -j DROP'

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable aerial-block-pod-imds.service
fi
if ! systemctl is-active --quiet aerial-block-pod-imds.service; then
  systemctl start aerial-block-pod-imds.service
fi

log "Ensuring Kubelet parallel image pulls and swap configuration"
install -d -m 0755 "$${KUBELET_CONF_DIR}"
if [[ ! -f "$${KUBELET_CONF_DIR}/10-parallel-pulls.conf" ]]; then
  cat > "$${KUBELET_CONF_DIR}/10-parallel-pulls.conf" <<'EOF'
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
serializeImagePulls: false
maxParallelImagePulls: 5
EOF
fi
if [[ ! -f "$${KUBELET_CONF_DIR}/20-swap.conf" ]]; then
  cat > "$${KUBELET_CONF_DIR}/20-swap.conf" <<'EOF'
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
failSwapOn: false
memorySwap:
  swapBehavior: LimitedSwap
EOF
  chmod 0644 "$${KUBELET_CONF_DIR}/20-swap.conf"
fi

log "Configuring Kubelet GCP Artifact Registry credential provider (*.pkg.dev)"
install -d -m 0755 "$${CRED_PROVIDER_BIN_DIR}"
if [[ ! -x "$${CRED_PROVIDER_BIN_DIR}/auth-provider-gcp" ]]; then
  cat > "$${CRED_PROVIDER_BIN_DIR}/auth-provider-gcp" <<'EOF'
#!/usr/bin/env python3
import json
import sys
import urllib.request

def main() -> None:
    req = urllib.request.Request(
        "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token",
        headers={"Metadata-Flavor": "Google"},
    )
    with urllib.request.urlopen(req, timeout=10) as resp:
        token = json.loads(resp.read().decode("utf-8"))["access_token"]
    out = {
        "kind": "CredentialProviderResponse",
        "apiVersion": "credentialprovider.kubelet.k8s.io/v1",
        "cacheKeyType": "Registry",
        "cacheDuration": "30m",
        "auth": {
            "*.pkg.dev": {"username": "oauth2accesstoken", "password": token},
            "*.gcr.io": {"username": "oauth2accesstoken", "password": token},
            "gcr.io": {"username": "oauth2accesstoken", "password": token},
        },
    }
    json.dump(out, sys.stdout)

if __name__ == "__main__":
    main()
EOF
  chmod 0755 "$${CRED_PROVIDER_BIN_DIR}/auth-provider-gcp"
fi

if [[ ! -f "$${CRED_PROVIDER_CONFIG}" ]]; then
  cat > "$${CRED_PROVIDER_CONFIG}" <<'EOF'
apiVersion: kubelet.config.k8s.io/v1
kind: CredentialProviderConfig
providers:
  - name: auth-provider-gcp
    matchImages:
      - "gcr.io"
      - "*.gcr.io"
      - "*.pkg.dev"
    defaultCacheDuration: "30m"
    apiVersion: credentialprovider.kubelet.k8s.io/v1
EOF
fi

log "Ensuring k3s configuration with unused bundled controllers disabled and Kubelet tuning flags"
install -d -m 0755 /etc/rancher/k3s
if [[ ! -f /etc/rancher/k3s/config.yaml ]]; then
  cat > /etc/rancher/k3s/config.yaml <<EOF
disable:
  - traefik
  - servicelb
  - helm-controller
kubelet-arg:
  - "image-credential-provider-config=$${CRED_PROVIDER_CONFIG}"
  - "image-credential-provider-bin-dir=$${CRED_PROVIDER_BIN_DIR}"
  - "housekeeping-interval=30s"
EOF
fi

log "Ensuring host sysctl and containerd disk-saving configuration"
install -d -m 0755 /etc/sysctl.d /var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d
if [[ ! -f /etc/sysctl.d/99-apparmor-unconfined.conf ]]; then
  printf 'kernel.apparmor_restrict_unprivileged_unconfined = 0\n' > /etc/sysctl.d/99-apparmor-unconfined.conf
  chmod 0644 /etc/sysctl.d/99-apparmor-unconfined.conf
fi
if [[ ! -f /etc/sysctl.d/99-aerial-inotify.conf ]]; then
  printf 'fs.inotify.max_user_instances = 8192\nfs.inotify.max_user_watches = 524288\n' > /etc/sysctl.d/99-aerial-inotify.conf
  chmod 0644 /etc/sysctl.d/99-aerial-inotify.conf
fi
if [[ ! -f /etc/sysctl.d/99-aerial-zram.conf ]]; then
  printf 'vm.swappiness = 100\nvm.page-cluster = 0\n' > /etc/sysctl.d/99-aerial-zram.conf
  chmod 0644 /etc/sysctl.d/99-aerial-zram.conf
fi
SYSCTL_BIN=""
for candidate in sysctl /sbin/sysctl /usr/sbin/sysctl; do
  if command -v "$${candidate}" >/dev/null 2>&1; then
    SYSCTL_BIN="$${candidate}"
    break
  fi
done
if [[ -n "$${SYSCTL_BIN}" ]]; then
  "$${SYSCTL_BIN}" -p /etc/sysctl.d/99-apparmor-unconfined.conf >/dev/null 2>&1 || true
  "$${SYSCTL_BIN}" -p /etc/sysctl.d/99-aerial-inotify.conf >/dev/null 2>&1 || true
  "$${SYSCTL_BIN}" -p /etc/sysctl.d/99-aerial-zram.conf >/dev/null 2>&1 || true
fi

log "Ensuring compressed zram swap systemd service"
install -d -m 0755 /usr/local/sbin
if [[ ! -f /usr/local/sbin/aerial-zram-swap.sh ]]; then
  cat > /usr/local/sbin/aerial-zram-swap.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail

if grep -qE '^/dev/zram0[[:space:]]' /proc/swaps; then
  exit 0
fi

modprobe zram

mem_kb="$(awk '/^MemTotal:/ { print $2; exit }' /proc/meminfo)"
target_bytes=$(( mem_kb * 1024 / 2 ))
max_bytes=4294967296
if [[ "$${target_bytes}" -gt "$${max_bytes}" ]]; then
  target_bytes="$${max_bytes}"
fi

zramctl --reset /dev/zram0 >/dev/null 2>&1 || true
if ! zramctl /dev/zram0 --size "$${target_bytes}" --algorithm zstd >/dev/null 2>&1; then
  if ! zramctl /dev/zram0 --size "$${target_bytes}" --algorithm lz4 >/dev/null 2>&1; then
    zramctl /dev/zram0 --size "$${target_bytes}"
  fi
fi

mkswap /dev/zram0
swapon -p 100 /dev/zram0
EOF
  chmod 0755 /usr/local/sbin/aerial-zram-swap.sh
fi
if [[ ! -f /etc/systemd/system/aerial-zram-swap.service ]]; then
  cat > /etc/systemd/system/aerial-zram-swap.service <<'EOF'
[Unit]
Description=Configure compressed zram swap device
After=local-fs.target
Before=k3s.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/aerial-zram-swap.sh

[Install]
WantedBy=multi-user.target
EOF
  chmod 0644 /etc/systemd/system/aerial-zram-swap.service
  systemctl daemon-reload
  systemctl enable aerial-zram-swap.service
fi
pin_k3s_node_name() {
  local dropin_dir="/etc/rancher/k3s/config.yaml.d"
  local dropin_file="$${dropin_dir}/10-node-name.yaml"
  if [[ -s "$${dropin_file}" ]]; then
    return 0
  fi
  local existing_nodes="" node_name=""
  if [[ -x /usr/local/bin/kubectl && -s /etc/rancher/k3s/k3s.yaml ]]; then
    existing_nodes="$$(/usr/local/bin/kubectl get nodes -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null | sed '/^$$/d' || true)"
    if [[ "$$(printf '%s\n' "$${existing_nodes}" | sed '/^$$/d' | wc -l)" -eq 1 ]]; then
      node_name="$${existing_nodes}"
    fi
  fi
  if [[ -z "$${node_name}" ]]; then
    node_name="$$(hostname -s 2>/dev/null || hostname)"
  fi
  if [[ -n "$${node_name}" ]]; then
    install -d -m 0755 "$${dropin_dir}"
    printf 'node-name: "%s"\n' "$${node_name}" > "$${dropin_file}"
    chmod 0644 "$${dropin_file}"
    log "Pinned k3s node-name to $${node_name}"
  fi
}

if ! systemctl is-active --quiet aerial-zram-swap.service; then
  if systemctl start aerial-zram-swap.service; then
    if systemctl is-active --quiet k3s.service; then
      pin_k3s_node_name
      log "Restarting k3s.service so kubelet picks up newly activated zram swap"
      systemctl restart k3s.service || log "WARNING: k3s restart failed"
    fi
  else
    log "WARNING: zram swap unavailable"
  fi
fi
if [[ ! -f /var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml ]]; then
  cat > /var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml <<'EOF'
[plugins.'io.containerd.cri.v1.images']
  discard_unpacked_layers = true
EOF
  chmod 0644 /var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml
fi

if [[ -x /usr/local/bin/k3s ]]; then
  if ! systemctl is-active --quiet k3s.service; then
    pin_k3s_node_name
    log "Detected pre-baked k3s binary; ensuring k3s.service is enabled and starting"
    systemctl enable k3s.service
    systemctl start --no-block k3s.service
  else
    log "Detected pre-baked k3s binary; k3s.service is already active"
  fi
else
  log "Installing k3s on stock Ubuntu"
  curl_retry https://get.k3s.io | sh -s - server
  K3S_VER="$(/usr/local/bin/k3s --version | awk 'NR==1 { gsub(/^v/, "", $3); split($3, a, /[.+-]/); if (a[1] ~ /^[0-9]+$/ && a[2] ~ /^[0-9]+$/) printf "%s.%s", a[1], a[2] }')"
  if [[ ! "$${K3S_VER}" =~ ^[0-9]+\.[0-9]+$ ]] || [[ "$(printf '1.35\n%s\n' "$${K3S_VER}" | sort -V | head -n1)" != "1.35" ]]; then
    log "ERROR: k3s version '$${K3S_VER:-unknown}' is < 1.35 or unparseable (ImageVolume requires >= 1.35)"
    exit 1
  fi
fi

log "Waiting for k3s node to become Ready"
for _ in $(seq 1 60); do
  if /usr/local/bin/kubectl get nodes 2>/dev/null | grep -q " Ready"; then
    break
  fi
  sleep 2
done

if ! command -v flux >/dev/null 2>&1; then
  log "Installing flux CLI"
  curl_retry https://fluxcd.io/install.sh | bash
fi

log "Ensuring Flux CD controllers are installed"
if ! /usr/local/bin/kubectl get namespace flux-system >/dev/null 2>&1; then
  if [[ -f "$${FLUX_MANIFEST}" ]]; then
    log "Applying pre-exported Flux manifest ($${FLUX_MANIFEST}) via server-side apply"
    /usr/local/bin/kubectl apply --server-side -f "$${FLUX_MANIFEST}"
  else
    log "Installing Flux CD via flux CLI"
    flux install
  fi
fi

log "Writing Setup Wizard URL to /var/lib/aerial/setup-wizard-url.txt"
(umask 0177; printf 'http://127.0.0.1:8080/setup\n' > /var/lib/aerial/setup-wizard-url.txt)
chmod 0600 /var/lib/aerial/setup-wizard-url.txt

if [[ -n "$${SETUP_WIZARD_ALLOWED_HOSTS}" ]]; then
  log "Pre-seeding ConfigMap/setup-wizard-env ALLOWED_HOSTS"
  /usr/local/bin/kubectl -n default create configmap setup-wizard-env \
    --from-literal="ALLOWED_HOSTS=$${SETUP_WIZARD_ALLOWED_HOSTS}" \
    --dry-run=client -o yaml | /usr/local/bin/kubectl apply -f -
fi

log "Applying Setup Wizard bootstrap manifest"
TMP_MANIFEST="$(mktemp)"
trap 'rm -f "$${TMP_MANIFEST}"' EXIT
if [[ -f "$${BOOTSTRAP_MANIFEST}" ]]; then
  cp "$${BOOTSTRAP_MANIFEST}" "$${TMP_MANIFEST}"
else
  curl_retry "$${BOOTSTRAP_FALLBACK_URL}" -o "$${TMP_MANIFEST}"
fi

if [[ -n "$${IMAGE_REGISTRY}" && "$${IMAGE_REGISTRY}" != "ghcr.io/azylman" ]]; then
  sed -i "s|ghcr.io/azylman|$${IMAGE_REGISTRY}|g" "$${TMP_MANIFEST}"
fi

/usr/local/bin/kubectl apply -f "$${TMP_MANIFEST}"

if ! /usr/local/bin/kubectl -n flux-system get kustomization aerial-infra >/dev/null 2>&1; then
  log "Applying preboot Flux GitRepository and Kustomization manifests"
  (
    TMP_PREBOOT="$(mktemp)" || exit 1
    trap 'rm -f "$${TMP_PREBOOT}"' EXIT
    if [[ -f "$${PREBOOT_FLUX_MANIFEST}" ]]; then
      cp "$${PREBOOT_FLUX_MANIFEST}" "$${TMP_PREBOOT}" || exit 1
    else
      curl_retry "$${PREBOOT_FLUX_FALLBACK_URL}" -o "$${TMP_PREBOOT}" || exit 1
    fi
    if [[ -n "$${IMAGE_REGISTRY}" && "$${IMAGE_REGISTRY}" != "ghcr.io/azylman" ]]; then
      sed -i "s|ghcr.io/azylman|$${IMAGE_REGISTRY}|g" "$${TMP_PREBOOT}" || exit 1
    fi
    /usr/local/bin/kubectl wait --for=condition=Established --timeout=120s \
      crd/gitrepositories.source.toolkit.fluxcd.io \
      crd/kustomizations.kustomize.toolkit.fluxcd.io || exit 1
    /usr/local/bin/kubectl apply --server-side -f "$${TMP_PREBOOT}" || exit 1
  ) || log "WARNING: preboot-flux apply failed; Setup Wizard can still bootstrap Flux"
fi

if [[ -n "$${CNPG_BACKUP_SECRET_ID}" ]]; then
  log "Provisioning bucket-scoped cnpg-gcs-credentials Secret for CloudNativePG backups"
  if ! /usr/local/bin/kubectl -n default get secret cnpg-gcs-credentials >/dev/null 2>&1; then
    (
      CNPG_SA_JSON="$(mktemp)" || exit 1
      trap 'rm -f "$${CNPG_SA_JSON}"' EXIT
      fetched=false
      for _ in 1 2 3 4 5; do
        if (umask 0177; fetch_secret "$${CNPG_BACKUP_SECRET_ID}" > "$${CNPG_SA_JSON}") && [[ -s "$${CNPG_SA_JSON}" ]]; then
          fetched=true
          break
        fi
        sleep 3
      done
      [[ "$${fetched}" == "true" ]] || exit 1
      /usr/local/bin/kubectl -n default create secret generic cnpg-gcs-credentials \
        --from-file="gcsCredentials=$${CNPG_SA_JSON}" || exit 1
    ) || log "WARNING: failed to provision cnpg-gcs-credentials Secret; backups can be configured later"
  fi
fi

if [[ "$${ENABLE_TAILSCALE}" == "true" && -n "$${TAILSCALE_SECRET_ID}" ]]; then
  log "Configuring Tailscale for private Day-2 dashboards and Home LAN subnet routing"
  (
    if ! command -v tailscale >/dev/null 2>&1; then
      curl_retry https://tailscale.com/install.sh | sh || exit 1
    fi
    systemctl enable --now tailscaled || exit 1
    TAILSCALE_AUTH_KEY="$(fetch_secret "$${TAILSCALE_SECRET_ID}")" || exit 1
    [[ -n "$${TAILSCALE_AUTH_KEY}" ]] || exit 1
    TS_ARGS=(--authkey="$${TAILSCALE_AUTH_KEY}" --ssh=false)
    if [[ "$${TAILSCALE_ACCEPT_ROUTES}" == "true" ]]; then
      TS_ARGS+=(--accept-routes)
    fi
    tailscale up "$${TS_ARGS[@]}" || exit 1
    unset TAILSCALE_AUTH_KEY
  ) || log "WARNING: Tailscale setup failed; primary IAP Setup Wizard path remains available"
fi

if [[ -n "$${CLOUDFLARE_SECRET_ID}" ]]; then
  log "Configuring Cloudflare Tunnel (cloudflared)"
  (
    if ! command -v cloudflared >/dev/null 2>&1; then
      ARCH="$(dpkg --print-architecture)" || exit 1
      curl_retry "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-$${ARCH}.deb" \
        -o /tmp/cloudflared.deb || exit 1
      dpkg -i /tmp/cloudflared.deb || exit 1
      rm -f /tmp/cloudflared.deb
    fi
    if ! systemctl is-active --quiet cloudflared; then
      CLOUDFLARE_TUNNEL_TOKEN="$(fetch_secret "$${CLOUDFLARE_SECRET_ID}")" || exit 1
      [[ -n "$${CLOUDFLARE_TUNNEL_TOKEN}" ]] || exit 1
      cloudflared service install "$${CLOUDFLARE_TUNNEL_TOKEN}" || exit 1
      unset CLOUDFLARE_TUNNEL_TOKEN
    fi
  ) || log "WARNING: Cloudflare Tunnel setup failed; primary IAP Setup Wizard path remains available"
fi

log "Waiting for deployment/setup-wizard rollout on NodePort 30090"
if ! /usr/local/bin/kubectl -n default rollout status deployment/setup-wizard --timeout=180s; then
  log "WARNING: setup-wizard rollout did not complete within 180s; check 'kubectl -n default get pods'"
fi

log "Aerial GCP node bootstrap complete"
