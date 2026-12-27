#!/usr/bin/env bash
set -euo pipefail
# Build an Aerial local VM qcow2 image via native chroot provisioning.
ARCH="arm64" DISK_SIZE="20G" OUTPUT="" ROOTFS_TAR=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch) ARCH="${2:?--arch requires a value}"; shift 2 ;;
    --disk-size) DISK_SIZE="${2:?--disk-size requires a value}"; shift 2 ;;
    --output) OUTPUT="${2:?--output requires a value}"; shift 2 ;;
    --rootfs-tar) ROOTFS_TAR="${2:?--rootfs-tar requires a value}"; shift 2 ;;
    -h|--help) echo "Usage: $0 [--arch arm64|amd64] [--disk-size 20G] [--output path] [--rootfs-tar path]"; exit 0 ;;
    *) echo "[aerial-chroot] ERROR: unknown argument: $1" >&2; exit 1 ;;
  esac
done
[[ -n "${OUTPUT}" ]] || OUTPUT="output-aerial-local-${ARCH}/aerial-k3s-${ARCH}.qcow2"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
SETUP_WIZARD_YAML="${REPO_ROOT}/k8s/bootstrap/setup-wizard.yaml"
PREBOOT_FLUX_YAML="${REPO_ROOT}/k8s/bootstrap/preboot-flux.yaml"
PROVISION_BASE="${REPO_ROOT}/deploy/packer/scripts/provision-base.sh"
PROVISION_LOCAL="${REPO_ROOT}/deploy/local/packer/scripts/provision-local.sh"; PRUNE_CACHE="${REPO_ROOT}/deploy/local/packer/scripts/aerial-prune-cache.sh"
for f in "${SETUP_WIZARD_YAML}" "${PREBOOT_FLUX_YAML}" "${PROVISION_BASE}" "${PROVISION_LOCAL}" "${PRUNE_CACHE}"; do
  [[ -f "${f}" ]] || { echo "[aerial-chroot] ERROR: missing ${f}" >&2; exit 1; }
done
WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/aerial-vm-chroot.XXXXXX")"
ROOTFS="${WORK_DIR}/rootfs"; mkdir -p "${ROOTFS}"
ATTACH_MODE="" BLOCK_DEV="" ROOTFS_MOUNTED=0 RESOLV_SAVED=0 FSTAB_SAVED=0
declare -a BIND_MOUNTS=()

restore_resolv() { [[ "${ROOTFS_MOUNTED}" -eq 1 && "${RESOLV_SAVED}" -eq 1 ]] || return 0; rm -f "${ROOTFS}/etc/resolv.conf" || true; mv "${WORK_DIR}/resolv.conf.orig" "${ROOTFS}/etc/resolv.conf" || true; RESOLV_SAVED=0; }
restore_fstab() { [[ "${ROOTFS_MOUNTED}" -eq 1 && "${FSTAB_SAVED}" -eq 1 ]] || return 0; mv "${WORK_DIR}/fstab.orig" "${ROOTFS}/etc/fstab" || true; FSTAB_SAVED=0; }
unmount_bind_mounts() {
  local i
  for (( i=${#BIND_MOUNTS[@]}-1; i>=0; i-- )); do mountpoint -q "${BIND_MOUNTS[$i]}" 2>/dev/null && { umount "${BIND_MOUNTS[$i]}" || umount -l "${BIND_MOUNTS[$i]}" || true; }; done
  BIND_MOUNTS=()
}
unmount_all() {
  unmount_bind_mounts
  [[ "${ROOTFS_MOUNTED}" -eq 1 ]] && { mountpoint -q "${ROOTFS}" 2>/dev/null && { umount "${ROOTFS}" || umount -l "${ROOTFS}" || true; }; ROOTFS_MOUNTED=0; }
}
detach_dev() { [[ -n "${BLOCK_DEV}" ]] || return 0; [[ "${ATTACH_MODE}" == "nbd" ]] && qemu-nbd --disconnect "${BLOCK_DEV}" >/dev/null 2>&1 || true; [[ "${ATTACH_MODE}" == "loop" ]] && losetup -d "${BLOCK_DEV}" >/dev/null 2>&1 || true; BLOCK_DEV=""; }
cleanup() { set +e; restore_fstab; restore_resolv; unmount_all; detach_dev; [[ -d "${WORK_DIR}" ]] && rm -rf "${WORK_DIR}"; }
trap cleanup EXIT
BASE_URL="https://cloud-images.ubuntu.com/releases/26.04/release"
IMG_NAME="ubuntu-26.04-server-cloudimg-${ARCH}.img"
WORK_IMG="${WORK_DIR}/${IMG_NAME}" RAW_IMG="${WORK_DIR}/disk.raw"
curl -fsSL --retry 3 --retry-all-errors --retry-delay 3 -o "${WORK_IMG}" "${BASE_URL}/${IMG_NAME}"
curl -fsSL --retry 3 --retry-all-errors --retry-delay 3 -o "${WORK_DIR}/SHA256SUMS" "${BASE_URL}/SHA256SUMS"
grep -E "[[:space:]]\*?${IMG_NAME}$" "${WORK_DIR}/SHA256SUMS" > "${WORK_DIR}/SHA256SUMS.target"
[[ -s "${WORK_DIR}/SHA256SUMS.target" ]] || { echo "[aerial-chroot] ERROR: ${IMG_NAME} missing from SHA256SUMS" >&2; exit 1; }
(cd "${WORK_DIR}" && sha256sum -c SHA256SUMS.target)
qemu-img resize "${WORK_IMG}" "${DISK_SIZE}"
if modprobe nbd max_part=8 2>/dev/null && [[ -b /dev/nbd0 ]] && qemu-nbd --connect=/dev/nbd0 "${WORK_IMG}" 2>/dev/null; then
  ATTACH_MODE="nbd" BLOCK_DEV="/dev/nbd0"
else
  qemu-img convert -O raw "${WORK_IMG}" "${RAW_IMG}"
  BLOCK_DEV="$(losetup --partscan -f --show "${RAW_IMG}")"; ATTACH_MODE="loop"
fi
partprobe "${BLOCK_DEV}" 2>/dev/null || true; udevadm settle 2>/dev/null || true
ROOT_PART=""
for _ in $(seq 1 10); do
  ROOT_PART="$(blkid -t LABEL=cloudimg-rootfs -o device 2>/dev/null | grep -F "${BLOCK_DEV}" | head -n1 || true)"
  [[ -b "${ROOT_PART}" ]] && break
  ROOT_PART="$(lsblk -rnpo NAME,FSTYPE "${BLOCK_DEV}" 2>/dev/null | awk '$2 == "ext4" { print $1; exit }' || true)"
  [[ -b "${ROOT_PART}" ]] && break; sleep 1
done
[[ -b "${ROOT_PART}" ]] || { echo "[aerial-chroot] ERROR: no ext4 root partition on ${BLOCK_DEV}" >&2; exit 1; }
PART_NUM="${ROOT_PART#"${BLOCK_DEV}"}"; PART_NUM="${PART_NUM#p}"
rc=0; growpart "${BLOCK_DEV}" "${PART_NUM}" || rc=$?; [[ "${rc}" -le 1 ]] || exit "${rc}"
rc=0; e2fsck -fy "${ROOT_PART}" || rc=$?; [[ "${rc}" -le 1 ]] || exit "${rc}"
resize2fs "${ROOT_PART}"
mount "${ROOT_PART}" "${ROOTFS}"; ROOTFS_MOUNTED=1
for sub in dev dev/pts proc sys run; do
  mkdir -p "${ROOTFS}/${sub}"; mount --bind "/${sub}" "${ROOTFS}/${sub}"; BIND_MOUNTS+=("${ROOTFS}/${sub}")
done
if [[ -L "${ROOTFS}/etc/resolv.conf" || -e "${ROOTFS}/etc/resolv.conf" ]]; then
  mv "${ROOTFS}/etc/resolv.conf" "${WORK_DIR}/resolv.conf.orig"; RESOLV_SAVED=1
fi
cp -L /etc/resolv.conf "${ROOTFS}/etc/resolv.conf"

run_chroot() { chroot "${ROOTFS}" /usr/bin/env -i PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin DEBIAN_FRONTEND=noninteractive bash "$1"; }
cp "${SETUP_WIZARD_YAML}" "${ROOTFS}/tmp/setup-wizard.yaml"
cp "${PREBOOT_FLUX_YAML}" "${ROOTFS}/tmp/preboot-flux.yaml"
cp "${PROVISION_BASE}" "${ROOTFS}/tmp/provision-base.sh"; chmod 0755 "${ROOTFS}/tmp/provision-base.sh"; run_chroot /tmp/provision-base.sh
cp "${PRUNE_CACHE}" "${ROOTFS}/tmp/aerial-prune-cache.sh"; chmod 0755 "${ROOTFS}/tmp/aerial-prune-cache.sh"; cp "${PROVISION_LOCAL}" "${ROOTFS}/tmp/provision-local.sh"; chmod 0755 "${ROOTFS}/tmp/provision-local.sh"; run_chroot /tmp/provision-local.sh
rm -f "${ROOTFS}/tmp/provision-local.sh" "${ROOTFS}/tmp/aerial-prune-cache.sh"
restore_resolv; fstrim -v "${ROOTFS}" || true
if [[ -n "${ROOTFS_TAR}" ]]; then
  unmount_bind_mounts
  mkdir -p "${ROOTFS}/proc" "${ROOTFS}/sys" "${ROOTFS}/dev" "${ROOTFS}/run" "${ROOTFS}/tmp" "$(dirname "${ROOTFS_TAR}")"
  [[ -e "${ROOTFS}/etc/fstab" ]] && { cp -a "${ROOTFS}/etc/fstab" "${WORK_DIR}/fstab.orig"; FSTAB_SAVED=1; }
  : > "${ROOTFS}/etc/fstab"
  TAR_COMPRESS=(-z); command -v pigz >/dev/null 2>&1 && TAR_COMPRESS=(-I pigz)
  tar --numeric-owner --xattrs --xattrs-include='*' --acls --one-file-system --exclude='./tmp/*' --exclude='./var/tmp/*' "${TAR_COMPRESS[@]}" -cf "${ROOTFS_TAR}" -C "${ROOTFS}" .
  restore_fstab
fi
unmount_all; detach_dev
mkdir -p "$(dirname "${OUTPUT}")"
if [[ "${ATTACH_MODE}" == "nbd" ]]; then qemu-img convert -c -O qcow2 "${WORK_IMG}" "${OUTPUT}"
else qemu-img convert -c -f raw -O qcow2 "${RAW_IMG}" "${OUTPUT}"; fi
echo "[aerial-chroot] Build complete: ${OUTPUT}"
