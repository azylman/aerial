#!/usr/bin/env bash
set -euo pipefail

# Pre-bake Ubuntu 26.04 LTS with k3s (>= 1.35 for ImageVolume), parallel kubelet pulls,
# Flux CLI + exported manifests, Setup Wizard manifest, and pre-seeded containerd images.
provision_k3s_image() {
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -y
  apt-get install -y --no-install-recommends apt-transport-https ca-certificates curl gnupg jq
  retry_cmd() {
    local desc="$1" attempt; shift
    for attempt in 1 2 3; do
      "$@" && return 0
      if [[ "${attempt}" -lt 3 ]]; then echo "[aerial-packer] WARN: ${desc} failed (attempt ${attempt}/3), retrying in 5s..." >&2; sleep 5; fi
    done
    echo "[aerial-packer] ERROR: ${desc} failed after 3 attempts" >&2; return 1
  }
  # Pin k3s v1.36.8+k3s1 to avoid kubernetes/kubernetes#144927 (v1.37.4 cpu.weight=100 -> 2537m).
  install_k3s() { curl -fsSL --retry 3 --retry-all-errors --retry-delay 3 https://get.k3s.io | INSTALL_K3S_VERSION="v1.36.8+k3s1" INSTALL_K3S_SKIP_START=true INSTALL_K3S_SKIP_ENABLE=true INSTALL_K3S_EXEC="server --disable traefik --disable helm-controller --kubelet-arg=housekeeping-interval=30s" sh -; }
  install_flux() { curl -fsSL --retry 3 --retry-all-errors --retry-delay 3 https://fluxcd.io/install.sh | bash; }
  retry_cmd "k3s installer" install_k3s
  local k3s_ver
  k3s_ver="$(/usr/local/bin/k3s --version | awk 'NR==1 { gsub(/^v/, "", $3); split($3, a, /[.+-]/); printf "%d.%d", a[1], a[2] }')"
  if [[ "$(printf '1.35\n%s\n' "${k3s_ver}" | sort -V | head -n1)" != "1.35" ]]; then
    echo "[aerial-packer] ERROR: k3s ${k3s_ver} < 1.35 (ImageVolume requires >= 1.35)" >&2
    return 1
  fi
  install -d -m 0755 /var/lib/rancher/k3s/agent/etc/kubelet.conf.d /var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d /etc/rancher/k3s /etc/sysctl.d /etc/systemd/journald.conf.d /opt/aerial/bootstrap
  # Prevent Ubuntu AppArmor from stacking cri-containerd.apparmor.d//&unconfined and blocking intra-container signals (e.g. Postgres latches, Go SIGURG).
  printf 'kernel.apparmor_restrict_unprivileged_unconfined = 0\n' > /etc/sysctl.d/99-apparmor-unconfined.conf
  # Raise inotify limits so Fluent Bit in_tail and kubelet watches do not exhaust Ubuntu's default instance limit (errno=24).
  printf 'fs.inotify.max_user_instances = 8192\nfs.inotify.max_user_watches = 524288\n' > /etc/sysctl.d/99-aerial-inotify.conf
  chmod 0644 /etc/sysctl.d/99-apparmor-unconfined.conf /etc/sysctl.d/99-aerial-inotify.conf
  printf 'apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nserializeImagePulls: false\nmaxParallelImagePulls: 2\n' > /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-parallel-pulls.conf
  printf 'apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nimageGCHighThresholdPercent: 70\nimageGCLowThresholdPercent: 55\nimageMinimumGCAge: 1h\n' > /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/15-image-gc.conf
  printf '[Journal]\nSystemMaxUse=500M\nRuntimeMaxUse=100M\n' > /etc/systemd/journald.conf.d/10-aerial-size.conf
  chmod 0644 /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/[12][05]-*.conf /etc/systemd/journald.conf.d/10-aerial-size.conf
  printf 'apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nfailSwapOn: false\nmemorySwap:\n  swapBehavior: LimitedSwap\n' > /var/lib/rancher/k3s/agent/etc/kubelet.conf.d/20-swap.conf
  cat <<'EOF' > /var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml
[plugins.'io.containerd.cri.v1.images']
  discard_unpacked_layers = true
EOF
  chmod 0644 /var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml
  retry_cmd "Flux CLI installer" install_flux
  flux install --export > /opt/aerial/bootstrap/flux-install.yaml && chmod 0644 /opt/aerial/bootstrap/flux-install.yaml && systemctl enable k3s.service
  install -D -m 0644 /tmp/setup-wizard.yaml /opt/aerial/bootstrap/setup-wizard.yaml && rm -f /tmp/setup-wizard.yaml
  if [[ -f /tmp/preboot-flux.yaml ]]; then
    install -D -m 0644 /tmp/preboot-flux.yaml /opt/aerial/bootstrap/preboot-flux.yaml && rm -f /tmp/preboot-flux.yaml
  fi
  install -d -m 0755 -o 1000 -g 1000 /var/lib/aerial/brain-data /var/lib/aerial/ci-cache /var/lib/aerial/codex-auth
  /usr/local/bin/k3s ctr --version >/dev/null
  /usr/local/bin/k3s crictl --version >/dev/null
  local ctr_tmp_dir ctr_cfg crictl_cfg ctr_sock="/run/k3s/containerd/containerd.sock" containerd_pid="" name flux_img listed_images
  local -a pulled_images=()
  ctr_tmp_dir="$(mktemp -d)"; ctr_cfg="${ctr_tmp_dir}/containerd.toml"; crictl_cfg="${ctr_tmp_dir}/crictl.yaml"
  cleanup_preseed() { [[ -n "${containerd_pid:-}" ]] && kill -0 "${containerd_pid}" 2>/dev/null && { kill "${containerd_pid}" 2>/dev/null || true; wait "${containerd_pid}" 2>/dev/null || true; }; rm -rf /run/k3s "${ctr_tmp_dir:-}"; }
  trap cleanup_preseed EXIT RETURN
  install -d -m 0755 /var/lib/rancher/k3s/agent/containerd /run/k3s/containerd
  printf 'runtime-endpoint: unix://%s\nimage-endpoint: unix://%s\n' "${ctr_sock}" "${ctr_sock}" > "${crictl_cfg}"
  cat <<'EOF' > "${ctr_cfg}"
version = 3
root = "/var/lib/rancher/k3s/agent/containerd"
state = "/run/k3s/containerd"
[grpc]
  address = "/run/k3s/containerd/containerd.sock"
[plugins.'io.containerd.cri.v1.images']
  snapshotter = "overlayfs"
  disable_snapshot_annotations = true
  discard_unpacked_layers = true
[plugins.'io.containerd.gc.v1.scheduler']
  deletion_threshold = 1
  mutation_threshold = 1
  schedule_delay = "0s"
  startup_delay = "0s"
EOF
  /var/lib/rancher/k3s/data/current/bin/containerd --config "${ctr_cfg}" &
  containerd_pid="$!"
  for _ in $(seq 1 30); do [[ -S "${ctr_sock}" ]] && break; sleep 1; done
  [[ -S "${ctr_sock}" ]] || { echo "[aerial-packer] ERROR: ${ctr_sock} did not appear within 30s" >&2; return 1; }
  pull_image() {
    local ref="$1" attempt
    for attempt in 1 2 3; do
      /usr/local/bin/k3s crictl --config "${crictl_cfg}" pull "${ref}" && { pulled_images+=("${ref}"); return 0; }
      sleep 3
    done
    echo "[aerial-packer] ERROR: failed to pull ${ref}" >&2; return 1
  }
  while IFS= read -r flux_img; do [[ -n "${flux_img}" ]] && pull_image "${flux_img}"; done < <(awk '/^[[:space:]]*image:[[:space:]]+/ { gsub(/["'\'']/, "", $2); print $2 }' /opt/aerial/bootstrap/flux-install.yaml | sort -u)
  # Harness images are multi-arch (linux/amd64 + linux/arm64); crictl pulls the guest's native architecture via CRI so discard_unpacked_layers applies.
  for name in aerial-setup-wizard aerial-harness-agy aerial-harness-claude aerial-harness-codex aerial-harness-muse; do pull_image "ghcr.io/azylman/${name}:latest"; done
  listed_images="$(/usr/local/bin/k3s ctr -a "${ctr_sock}" -n k8s.io images ls -q)"
  for name in "${pulled_images[@]}"; do grep -Fqx "${name}" <<<"${listed_images}" || { echo "[aerial-packer] ERROR: missing ${name}" >&2; return 1; }; done
  kill "${containerd_pid}" && wait "${containerd_pid}" || true; containerd_pid=""
  rm -rf /run/k3s "${ctr_tmp_dir}"; trap - EXIT RETURN
  apt-get purge -y snapd apport && rm -rf /var/cache/snapd /snap
  apt-get autoremove -y && apt-get clean && rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/*
  cloud-init clean --logs || true; truncate -s 0 /etc/machine-id; rm -f /var/lib/dbus/machine-id
  echo "[aerial-packer] Base image provisioning complete."
}
provision_k3s_image "$@"
