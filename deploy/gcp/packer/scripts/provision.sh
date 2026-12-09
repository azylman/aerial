#!/usr/bin/env bash
set -euo pipefail

# Pre-bake Ubuntu 26.04 LTS with k3s (enabled for first-boot parallelism), Flux CLI and exported manifests,
# Kubelet GCP credential provider, IMDS block unit, and pre-seeded containerd images.
provision_k3s_image() {
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -y
  apt-get install -y --no-install-recommends apt-transport-https ca-certificates curl gnupg jq
  curl -fsSL https://get.k3s.io | INSTALL_K3S_SKIP_START=true INSTALL_K3S_SKIP_ENABLE=true INSTALL_K3S_EXEC="server --disable traefik" sh -
  install -d -m 0755 /var/lib/rancher/k3s/agent/etc/kubelet.conf.d /var/lib/rancher/credentialprovider/bin /etc/rancher/k3s /opt/aerial/bootstrap
  printf 'apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nserializeImagePulls: false\nmaxParallelImagePulls: 5\n' > /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-parallel-pulls.conf
  chmod 0644 /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-parallel-pulls.conf
  curl -fsSL https://fluxcd.io/install.sh | bash
  flux install --export > /opt/aerial/bootstrap/flux-install.yaml && chmod 0644 /opt/aerial/bootstrap/flux-install.yaml
  cat <<'EOF' > /var/lib/rancher/credentialprovider/bin/auth-provider-gcp
#!/usr/bin/env bash
set -euo pipefail
resp="$(curl -fsSL -H 'Metadata-Flavor: Google' 'http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token')"
token="$(printf '%s' "${resp}" | jq -r '.access_token')"
cache_secs=$(( $(printf '%s' "${resp}" | jq -r '.expires_in // 0 | floor') - 60 ))
(( cache_secs < 0 )) && cache_secs=0; (( cache_secs > 1800 )) && cache_secs=1800
jq -n --arg token "${token}" --arg dur "${cache_secs}s" '{kind:"CredentialProviderResponse",apiVersion:"credentialprovider.kubelet.k8s.io/v1",cacheKeyType:"Registry",cacheDuration:$dur,auth:{"*.pkg.dev":{username:"oauth2accesstoken",password:$token},"*.gcr.io":{username:"oauth2accesstoken",password:$token},"gcr.io":{username:"oauth2accesstoken",password:$token}}}'
EOF
  chmod 0755 /var/lib/rancher/credentialprovider/bin/auth-provider-gcp
  cat <<'EOF' > /var/lib/rancher/credentialprovider/config.yaml
apiVersion: kubelet.config.k8s.io/v1
kind: CredentialProviderConfig
providers:
  - name: auth-provider-gcp
    args: [get-credentials]
    matchImages: ["*.pkg.dev", "*.gcr.io", "gcr.io"]
    defaultCacheDuration: "30m"
    apiVersion: credentialprovider.kubelet.k8s.io/v1
EOF
  chmod 0644 /var/lib/rancher/credentialprovider/config.yaml
  cat <<'EOF' > /etc/rancher/k3s/config.yaml
disable: [traefik]
kubelet-arg:
  - "image-credential-provider-config=/var/lib/rancher/credentialprovider/config.yaml"
  - "image-credential-provider-bin-dir=/var/lib/rancher/credentialprovider/bin"
EOF
  chmod 0644 /etc/rancher/k3s/config.yaml
  cat <<'EOF' > /etc/systemd/system/aerial-block-pod-imds.service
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
  chmod 0644 /etc/systemd/system/aerial-block-pod-imds.service
  systemctl enable aerial-block-pod-imds.service k3s.service
  install -D -m 0644 /tmp/setup-wizard.yaml /opt/aerial/bootstrap/setup-wizard.yaml && rm -f /tmp/setup-wizard.yaml
  install -d -m 0755 -o 1000 -g 1000 /var/lib/aerial/brain-data /var/lib/aerial/ci-cache /var/lib/aerial/codex-auth
  /usr/local/bin/k3s ctr --version >/dev/null
  local ctr_tmp_dir ctr_cfg ctr_sock="/run/k3s/containerd/containerd.sock" containerd_pid="" name flux_img listed_images; local -a pulled_images=()
  ctr_tmp_dir="$(mktemp -d)"; ctr_cfg="${ctr_tmp_dir}/containerd.toml"
  cleanup_preseed() { [[ -n "${containerd_pid:-}" ]] && kill -0 "${containerd_pid}" 2>/dev/null && { kill "${containerd_pid}" 2>/dev/null || true; wait "${containerd_pid}" 2>/dev/null || true; }; rm -rf /run/k3s "${ctr_tmp_dir}"; }
  trap cleanup_preseed EXIT RETURN
  install -d -m 0755 /var/lib/rancher/k3s/agent/containerd /run/k3s/containerd
  cat <<'EOF' > "${ctr_cfg}"
version = 3
root = "/var/lib/rancher/k3s/agent/containerd"
state = "/run/k3s/containerd"
[grpc]
  address = "/run/k3s/containerd/containerd.sock"
[plugins.'io.containerd.cri.v1.images']
  snapshotter = "overlayfs"
  disable_snapshot_annotations = true
EOF
  /var/lib/rancher/k3s/data/current/bin/containerd --config "${ctr_cfg}" &
  containerd_pid="$!"
  for _ in $(seq 1 30); do [[ -S "${ctr_sock}" ]] && break; sleep 1; done
  [[ -S "${ctr_sock}" ]] || { echo "[aerial-packer] ERROR: ${ctr_sock} did not appear within 30s" >&2; return 1; }
  pull_image() {
    local ref="$1" attempt
    for attempt in 1 2 3; do
      /usr/local/bin/k3s ctr -a "${ctr_sock}" -n k8s.io images pull --snapshotter overlayfs --platform linux/amd64 "${ref}" && { pulled_images+=("${ref}"); return 0; }
      sleep 3
    done
    echo "[aerial-packer] ERROR: failed to pull ${ref}" >&2; return 1
  }
  pull_image "ghcr.io/azylman/aerial-setup-wizard:latest"
  while IFS= read -r flux_img; do [[ -n "${flux_img}" ]] && pull_image "${flux_img}"; done < <(awk '/^[[:space:]]*image:[[:space:]]+/ { gsub(/["'\'']/, "", $2); print $2 }' /opt/aerial/bootstrap/flux-install.yaml | sort -u)
  for name in aerial-harness-agy aerial-harness-claude aerial-harness-codex aerial-harness-muse; do pull_image "ghcr.io/azylman/${name}:latest"; done
  listed_images="$(/usr/local/bin/k3s ctr -a "${ctr_sock}" -n k8s.io images ls -q)"
  for name in "${pulled_images[@]}"; do grep -Fqx "${name}" <<<"${listed_images}" || { echo "[aerial-packer] ERROR: missing ${name}" >&2; return 1; }; done
  kill "${containerd_pid}" && wait "${containerd_pid}" || true; containerd_pid=""
  rm -rf /run/k3s "${ctr_tmp_dir}"; trap - EXIT RETURN
  apt-get purge -y snapd apport && rm -rf /var/cache/snapd /snap
  apt-get autoremove -y && apt-get clean && rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/*
  cloud-init clean --logs || true; truncate -s 0 /etc/machine-id; rm -f /var/lib/dbus/machine-id
  echo "[aerial-packer] Golden image provisioning complete."
}
provision_k3s_image "$@"
