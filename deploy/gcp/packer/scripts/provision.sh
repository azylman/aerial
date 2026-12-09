#!/usr/bin/env bash
set -euo pipefail

# Pre-bake Ubuntu 26.04 LTS with k3s (disabled until first boot), Flux CLI,
# Kubelet GCP Artifact Registry credential provider, and Aerial bootstrap files.

provision_k3s_image() {
  export DEBIAN_FRONTEND=noninteractive
  echo "[aerial-packer] Installing base packages..."
  apt-get update -y
  apt-get install -y --no-install-recommends apt-transport-https ca-certificates curl gnupg jq skopeo zstd
  echo "[aerial-packer] Pre-installing k3s binary (skipping start and enable)..."
  curl -fsSL https://get.k3s.io | INSTALL_K3S_SKIP_START=true INSTALL_K3S_SKIP_ENABLE=true INSTALL_K3S_EXEC="server --disable traefik" sh -
  echo "[aerial-packer] Writing kubelet parallel image pull drop-in..."
  install -d -m 0755 /var/lib/rancher/k3s/agent/etc/kubelet.conf.d
  cat <<'EOF' > /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-parallel-pulls.conf
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
serializeImagePulls: false
maxParallelImagePulls: 5
EOF
  chmod 0644 /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-parallel-pulls.conf
  echo "[aerial-packer] Pre-installing Flux CLI..."
  curl -fsSL https://fluxcd.io/install.sh | bash
  echo "[aerial-packer] Installing Kubelet GCP credential provider at k3s default paths..."
  install -d -m 0755 /var/lib/rancher/credentialprovider/bin
  cat <<'EOF' > /var/lib/rancher/credentialprovider/bin/auth-provider-gcp
#!/usr/bin/env bash
set -euo pipefail
resp="$(curl -fsSL -H 'Metadata-Flavor: Google' \
  'http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token')"
token="$(printf '%s' "${resp}" | jq -r '.access_token')"
expires_in="$(printf '%s' "${resp}" | jq -r '.expires_in // 0 | floor')"
cache_secs=$(( expires_in - 60 ))
if (( cache_secs < 0 )); then cache_secs=0; fi
if (( cache_secs > 1800 )); then cache_secs=1800; fi
jq -n --arg token "${token}" --arg dur "${cache_secs}s" '{
  kind: "CredentialProviderResponse",
  apiVersion: "credentialprovider.kubelet.k8s.io/v1",
  cacheKeyType: "Registry",
  cacheDuration: $dur,
  auth: {
    "*.pkg.dev": {username: "oauth2accesstoken", password: $token},
    "*.gcr.io":  {username: "oauth2accesstoken", password: $token},
    "gcr.io":    {username: "oauth2accesstoken", password: $token}
  }
}'
EOF
  chmod 0755 /var/lib/rancher/credentialprovider/bin/auth-provider-gcp

  cat <<'EOF' > /var/lib/rancher/credentialprovider/config.yaml
apiVersion: kubelet.config.k8s.io/v1
kind: CredentialProviderConfig
providers:
  - name: auth-provider-gcp
    args:
      - get-credentials
    matchImages:
      - "*.pkg.dev"
      - "*.gcr.io"
      - "gcr.io"
    defaultCacheDuration: "30m"
    apiVersion: credentialprovider.kubelet.k8s.io/v1
EOF
  chmod 0644 /var/lib/rancher/credentialprovider/config.yaml
  echo "[aerial-packer] Installing setup-wizard bootstrap manifest and persistent directories..."
  install -D -m 0644 /tmp/setup-wizard.yaml /opt/aerial/bootstrap/setup-wizard.yaml
  rm -f /tmp/setup-wizard.yaml

  install -d -m 0755 -o 1000 -g 1000 /var/lib/aerial/brain-data /var/lib/aerial/ci-cache /var/lib/aerial/codex-auth
  echo "[aerial-packer] Pre-baking setup-wizard and CLI harness OCI images..."
  install -d -m 0755 /var/lib/rancher/k3s/agent/images
  local img_tmp_dir name ref tmp_tar out_zst
  img_tmp_dir="$(mktemp -d)"
  # shellcheck disable=SC2064
  trap "rm -rf '${img_tmp_dir}'" EXIT RETURN
  for name in aerial-setup-wizard aerial-harness-agy aerial-harness-claude aerial-harness-codex aerial-harness-muse; do
    ref="ghcr.io/azylman/${name}:latest"
    tmp_tar="${img_tmp_dir}/${name}.tar"
    out_zst="/var/lib/rancher/k3s/agent/images/${name}.tar.zst"
    rm -f "${tmp_tar}"
    skopeo copy --retry-times 3 --override-os linux --override-arch amd64 "docker://${ref}" "docker-archive:${tmp_tar}:${ref}"
    zstd -T0 --rm -o "${out_zst}" "${tmp_tar}"
    chmod 0644 "${out_zst}"
  done
  rm -rf "${img_tmp_dir}"
  trap - EXIT RETURN
  echo "[aerial-packer] Cleaning apt caches, cloud-init state, and temporary files..."
  apt-get autoremove -y && apt-get clean
  rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/*
  cloud-init clean --logs || true
  truncate -s 0 /etc/machine-id
  rm -f /var/lib/dbus/machine-id

  echo "[aerial-packer] Golden image provisioning complete."
}

provision_k3s_image "$@"
