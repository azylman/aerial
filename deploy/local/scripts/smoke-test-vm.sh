#!/usr/bin/env bash
set -euo pipefail
# Boot an Aerial local VM qcow2 on a disposable COW overlay and verify cloud-init + k3s readiness.
ARCH="" IMAGE="" TIMEOUT=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch) ARCH="${2:?--arch requires a value}"; shift 2 ;;
    --image) IMAGE="${2:?--image requires a value}"; shift 2 ;;
    --timeout) TIMEOUT="${2:?--timeout requires a value}"; shift 2 ;;
    -h|--help) echo "Usage: $0 --arch <arm64|amd64> --image <path-to-qcow2> [--timeout <seconds>]"; exit 0 ;;
    *) echo "[aerial-smoke] ERROR: unknown argument: $1" >&2; exit 1 ;;
  esac
done
case "${ARCH}" in
  amd64) : "${TIMEOUT:=240}" ;;
  arm64) : "${TIMEOUT:=600}" ;;
  *) echo "[aerial-smoke] ERROR: --arch must be arm64 or amd64 (got '${ARCH}')" >&2; exit 1 ;;
esac
[[ -n "${IMAGE}" && -f "${IMAGE}" ]] || { echo "[aerial-smoke] ERROR: missing --image '${IMAGE}'" >&2; exit 1; }
[[ "${TIMEOUT}" =~ ^[0-9]+$ && "${TIMEOUT}" -gt 0 ]] || { echo "[aerial-smoke] ERROR: invalid --timeout '${TIMEOUT}'" >&2; exit 1; }

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/aerial-vm-smoke.XXXXXX")"
QEMU_PID=""
cleanup() {
  set +e
  if [[ -n "${QEMU_PID}" ]] && kill -0 "${QEMU_PID}" 2>/dev/null; then
    kill "${QEMU_PID}" 2>/dev/null || true
    for _ in 1 2 3 4 5; do kill -0 "${QEMU_PID}" 2>/dev/null || break; sleep 1; done
    kill -9 "${QEMU_PID}" 2>/dev/null || true; wait "${QEMU_PID}" 2>/dev/null || true
  fi
  [[ -d "${WORK_DIR}" ]] && rm -rf "${WORK_DIR}"
}
trap cleanup EXIT
dump_console() { echo "[aerial-smoke] --- console.log tail ---" >&2; [[ -f "${CONSOLE_LOG}" ]] && tail -n 80 "${CONSOLE_LOG}" >&2 || true; }
IMAGE_ABS="$(realpath "${IMAGE}")"
OVERLAY="${WORK_DIR}/smoke.qcow2" SEED_DIR="${WORK_DIR}/seed"
CIDATA_ISO="${WORK_DIR}/cidata.iso" CONSOLE_LOG="${WORK_DIR}/console.log"
mkdir -p "${SEED_DIR}"
qemu-img create -f qcow2 -b "${IMAGE_ABS}" -F qcow2 "${OVERLAY}" >/dev/null
printf 'instance-id: aerial-smoke-test\nlocal-hostname: aerial-smoke\n' > "${SEED_DIR}/meta-data"
cat > "${SEED_DIR}/user-data" <<'EOF'
#cloud-config
write_files:
  - path: /run/aerial-skip-preboot-infra
    permissions: '0644'
    content: "1\n"
runcmd:
  - |
    set -eu
    systemctl is-enabled aerial-k3s-start.timer
    systemctl is-enabled aerial-data-mount.service
    systemctl is-enabled aerial-first-boot.service
    /usr/local/bin/k3s --version
    test -s /opt/aerial/bootstrap/flux-install.yaml
    test -s /opt/aerial/bootstrap/preboot-flux.yaml
    test -s /opt/aerial/bootstrap/setup-wizard.yaml
    echo "AERIAL_BOOT_SMOKE_OK" | tee /dev/console
    poweroff
EOF
xorriso -as mkisofs -output "${CIDATA_ISO}" -volid cidata -joliet -rock "${SEED_DIR}" >/dev/null 2>&1
: > "${CONSOLE_LOG}"
declare -a QEMU_CMD=()
VM_CPUS="$(nproc 2>/dev/null || echo 2)"; (( VM_CPUS > 4 )) && VM_CPUS=4; (( VM_CPUS < 2 )) && VM_CPUS=2
if [[ "${ARCH}" == "amd64" ]]; then
  QEMU_CMD=(qemu-system-x86_64 -machine q35)
  if [[ -r /dev/kvm ]]; then QEMU_CMD+=(-accel kvm -cpu host); else QEMU_CMD+=(-accel tcg -cpu max); fi
  QEMU_CMD+=(-m 4096 -smp "${VM_CPUS}" -drive "file=${OVERLAY},if=virtio,format=qcow2" -cdrom "${CIDATA_ISO}")
else
  AAVMF_CODE="" AAVMF_VARS=""
  for f in /usr/share/AAVMF/AAVMF_CODE.fd /usr/share/AAVMF/AAVMF_CODE.no-secboot.fd /usr/share/qemu-efi-aarch64/QEMU_EFI.fd; do
    [[ -f "${f}" ]] && { AAVMF_CODE="${f}"; break; }
  done
  for f in /usr/share/AAVMF/AAVMF_VARS.fd /usr/share/qemu-efi-aarch64/QEMU_VARS.fd; do
    [[ -f "${f}" ]] && { AAVMF_VARS="${f}"; break; }
  done
  [[ -n "${AAVMF_CODE}" && -n "${AAVMF_VARS}" ]] || { echo "[aerial-smoke] ERROR: AAVMF firmware not found" >&2; exit 1; }
  cp "${AAVMF_VARS}" "${WORK_DIR}/AAVMF_VARS.fd"
  QEMU_CMD=(qemu-system-aarch64 -machine virt -m 4096 -smp "${VM_CPUS}")
  if [[ -r /dev/kvm ]]; then QEMU_CMD+=(-accel kvm -cpu host); else QEMU_CMD+=(-accel tcg -cpu cortex-a72); fi
  QEMU_CMD+=(-drive "if=pflash,format=raw,readonly=on,file=${AAVMF_CODE}" -drive "if=pflash,format=raw,file=${WORK_DIR}/AAVMF_VARS.fd" -drive "if=none,id=hd0,file=${OVERLAY},format=qcow2" -device virtio-blk-pci,drive=hd0 -device virtio-scsi-pci,id=scsi0 -drive "if=none,id=cd0,file=${CIDATA_ISO},format=raw,readonly=on" -device scsi-cd,bus=scsi0.0,drive=cd0)
fi
QEMU_CMD+=(-nographic -no-reboot -monitor none -serial "file:${CONSOLE_LOG}")
echo "[aerial-smoke] Booting ${ARCH} smoke VM (timeout=${TIMEOUT}s) from ${IMAGE_ABS}"
"${QEMU_CMD[@]}" >/dev/null 2>&1 &
QEMU_PID=$!
START_TS="$(date +%s)"
while true; do
  grep -q "AERIAL_BOOT_SMOKE_OK" "${CONSOLE_LOG}" 2>/dev/null && { echo "[aerial-smoke] PASS: AERIAL_BOOT_SMOKE_OK observed."; exit 0; }
  if grep -Eq "Kernel panic|You are in emergency mode" "${CONSOLE_LOG}" 2>/dev/null; then
    echo "[aerial-smoke] FAIL: kernel panic or emergency mode detected." >&2; dump_console; exit 1
  fi
  if ! kill -0 "${QEMU_PID}" 2>/dev/null; then
    grep -q "AERIAL_BOOT_SMOKE_OK" "${CONSOLE_LOG}" 2>/dev/null && { echo "[aerial-smoke] PASS: AERIAL_BOOT_SMOKE_OK observed."; exit 0; }
    echo "[aerial-smoke] FAIL: QEMU exited before AERIAL_BOOT_SMOKE_OK." >&2; dump_console; exit 1
  fi
  (( $(date +%s) - START_TS >= TIMEOUT )) && { echo "[aerial-smoke] FAIL: timed out after ${TIMEOUT}s." >&2; dump_console; exit 1; }
  sleep 2
done
