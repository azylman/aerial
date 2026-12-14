#!/usr/bin/env bash
set -euo pipefail

resolve_desktop_release_tag() {
  printf '%s\n' "$1" | awk '
    { buf = buf $0 "\n" }
    END {
      n = split(buf, parts, "</id>")
      for (i = 1; i < n; i++) {
        s = parts[i]
        if (match(s, /<id>tag:github\.com,2008:Repository\/[0-9]+\//)) {
          tag = substr(s, RSTART + RLENGTH)
          if (sv == "" && substr(tag, 1, 9) == "desktop/v" && index(substr(tag, 10), "-") == 0) sv = tag
          else if (lg == "" && substr(tag, 1, 8) == "desktop-") lg = tag
        }
      }
      if (sv != "") print sv; else if (lg != "") print lg
    }
  '
}

install_linux() {
  local version="latest"
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --version) version="${2:?missing value for --version}"; shift 2 ;;
      *) echo "unknown argument: $1" >&2; return 1 ;;
    esac
  done
  [[ "$(uname -s)" == "Linux" ]] || { echo "Aerial Linux installer requires Linux" >&2; return 1; }
  local arch out_arch qemu_bin; arch="$(uname -m)"
  case "${arch}" in
    x86_64|amd64) out_arch="x86_64"; qemu_bin="qemu-system-x86_64" ;;
    aarch64|arm64) out_arch="arm64"; qemu_bin="qemu-system-aarch64" ;;
    *) echo "unsupported Linux architecture: ${arch}" >&2; return 1 ;;
  esac
  local kvm_path="${AERIAL_KVM_PATH:-/dev/kvm}"
  [[ -e "${kvm_path}" ]] || { echo "KVM device not found at ${kvm_path}. Hardware virtualization (KVM) is required; non-KVM VPS instances are not supported." >&2; return 1; }
  [[ -r "${kvm_path}" && -w "${kvm_path}" ]] || { echo "Cannot access ${kvm_path} (read/write required). Add your user to the kvm group: sudo usermod -aG kvm \"\$USER\" && newgrp kvm" >&2; return 1; }
  local req_cmd
  for req_cmd in "${qemu_bin}" qemu-img ssh; do
    command -v "${req_cmd}" >/dev/null 2>&1 || { echo "missing required dependency: ${req_cmd}" >&2; return 1; }
  done
  if [[ "${out_arch}" == "arm64" ]]; then
    local uefi_found="" candidate
    if [[ -n "${AERIAL_UEFI_PATH:-}" ]]; then
      [[ -f "${AERIAL_UEFI_PATH}" ]] && uefi_found="${AERIAL_UEFI_PATH}"
    else
      for candidate in /usr/share/AAVMF/AAVMF_CODE.fd /usr/share/qemu-efi-aarch64/QEMU_EFI.fd /usr/share/edk2/aarch64/QEMU_EFI.fd; do
        [[ -f "${candidate}" ]] && { uefi_found="${candidate}"; break; }
      done
    fi
    [[ -n "${uefi_found}" ]] || { echo "missing arm64 UEFI firmware (AAVMF_CODE.fd or QEMU_EFI.fd). Install qemu-efi-aarch64 or edk2-aarch64." >&2; return 1; }
  fi
  local base_url="${AERIAL_RELEASE_URL:-}"
  if [[ -z "${base_url}" ]]; then
    if [[ "${version}" == "latest" ]]; then
      local feed_url="${AERIAL_RELEASES_FEED_URL:-https://github.com/azylman/aerial/releases.atom}" resolved_version
      resolved_version="$(resolve_desktop_release_tag "$(curl --proto '=https' --tlsv1.2 -fsSL -H "Accept: application/atom+xml" "${feed_url}")")"
      [[ -n "${resolved_version}" ]] || { echo "no published desktop release found at ${feed_url}" >&2; return 1; }
      base_url="https://github.com/azylman/aerial/releases/download/${resolved_version}"
    else
      base_url="https://github.com/azylman/aerial/releases/download/${version}"
    fi
  fi
  local work_dir archive="Aerial-linux-${out_arch}.tar.gz"
  work_dir="$(mktemp -d)"; trap 'rm -rf "${work_dir}"' RETURN
  curl --proto '=https' --tlsv1.2 -fsSL "${base_url}/${archive}" -o "${work_dir}/${archive}"
  curl --proto '=https' --tlsv1.2 -fsSL "${base_url}/SHA256SUMS" -o "${work_dir}/SHA256SUMS"
  local expected
  expected="$(awk -v f="${archive}" '$2 == f {print $1}' "${work_dir}/SHA256SUMS")"
  [[ -n "${expected}" ]] || { echo "checksum entry missing for ${archive}" >&2; return 1; }
  echo "${expected}  ${work_dir}/${archive}" | sha256sum -c -
  local install_dir="${AERIAL_INSTALL_DIR:-${HOME}/.local/share/aerial-cli}" bin_dir="${AERIAL_BIN_DIR:-${HOME}/.local/bin}" parent_dir stage_dir backup_dir=""
  parent_dir="$(dirname "${install_dir}")"; mkdir -p "${parent_dir}" "${bin_dir}"
  stage_dir="$(mktemp -d "${parent_dir}/.aerial-cli.XXXXXX")"
  tar -xzf "${work_dir}/${archive}" -C "${stage_dir}"
  [[ -x "${stage_dir}/aerial/bin/aerial" ]] || { rm -rf "${stage_dir}"; echo "extracted archive missing aerial/bin/aerial" >&2; return 1; }
  if [[ -e "${install_dir}" ]]; then
    if [[ ! -d "${install_dir}" ]] || { [[ -n "$(ls -A "${install_dir}")" ]] && [[ ! ( -f "${install_dir}/bin/aerial" && -f "${install_dir}/lima/bin/limactl" ) ]]; }; then
      rm -rf "${stage_dir}"; echo "refusing to overwrite ${install_dir} (not an empty dir or existing Aerial CLI install)" >&2; return 1
    fi
    backup_dir="${parent_dir}/.aerial-cli-backup.$$"; rm -rf "${backup_dir}"; mv "${install_dir}" "${backup_dir}"
  fi
  if mv "${stage_dir}/aerial" "${install_dir}"; then
    rm -rf "${stage_dir}"; [[ -z "${backup_dir}" ]] || rm -rf "${backup_dir}"
  else
    [[ -z "${backup_dir}" ]] || mv "${backup_dir}" "${install_dir}"; rm -rf "${stage_dir}"
    echo "failed to install Aerial CLI to ${install_dir}" >&2; return 1
  fi
  ln -sfn "${install_dir}/bin/aerial" "${bin_dir}/aerial"
  case ":${PATH}:" in *":${bin_dir}:"*) ;; *) printf 'Warning: %s is not in your PATH. Add it with:\n  export PATH="%s:$PATH"\n' "${bin_dir}" "${bin_dir}" ;; esac
  printf 'Installed Aerial CLI to %s (symlinked at %s/aerial)\nNext steps:\n' "${install_dir}" "${bin_dir}"
  printf '  1. Start the local cluster: aerial up\n  2. Enable auto-start on boot: aerial service install\n'
}

if [[ -z "${BASH_SOURCE[0]:-}" || "${BASH_SOURCE[0]:-}" == "$0" ]]; then
  install_linux "$@"
fi
