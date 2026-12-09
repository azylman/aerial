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
  curl -fsSL https://fluxcd.io/install.sh | bash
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
  echo "[aerial-packer] Pre-baking setup-wizard, Flux controller, and CLI harness OCI images..."
  install -d -m 0755 /var/lib/rancher/k3s/agent/images /opt/aerial/images
  local img_tmp_dir name flux_export flux_img flux_base
  img_tmp_dir="$(mktemp -d)"
  # shellcheck disable=SC2064
  trap "rm -rf '${img_tmp_dir}'" EXIT RETURN
  bake_image() {
    local tar="${img_tmp_dir}/$(basename "$2" .tar.zst).tar"
    rm -f "${tar}"
    skopeo copy --retry-times 3 --override-os linux --override-arch amd64 "docker://$1" "docker-archive:${tar}:$1"
    zstd -T0 --rm -o "$2" "${tar}" && chmod 0644 "$2"
  }
  bake_image "ghcr.io/azylman/aerial-setup-wizard:latest" "/var/lib/rancher/k3s/agent/images/aerial-setup-wizard.tar.zst"
  flux_export="$(flux install --export)"
  while IFS= read -r flux_img; do
    [[ -n "${flux_img}" ]] || continue
    flux_base="${flux_img##*/}"; flux_base="${flux_base%%[@:]*}"; flux_base="${flux_base//[^a-zA-Z0-9._-]/-}"
    bake_image "${flux_img}" "/var/lib/rancher/k3s/agent/images/flux-${flux_base}.tar.zst"
  done < <(printf '%s\n' "${flux_export}" | awk '/^[[:space:]]*image:[[:space:]]+/ { gsub(/["'\'']/, "", $2); print $2 }' | sort -u)
  for name in aerial-harness-agy aerial-harness-claude aerial-harness-codex aerial-harness-muse; do
    bake_image "ghcr.io/azylman/${name}:latest" "/opt/aerial/images/${name}.tar.zst"
  done
  rm -rf "${img_tmp_dir}"
  trap - EXIT RETURN
  apt-get autoremove -y && apt-get clean
  rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/*
  cloud-init clean --logs || true
  truncate -s 0 /etc/machine-id
  rm -f /var/lib/dbus/machine-id
  echo "[aerial-packer] Golden image provisioning complete."
}

provision_k3s_image "$@"
