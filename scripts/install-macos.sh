#!/usr/bin/env bash
set -euo pipefail

install_macos() {
  local version="latest"
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --version)
        version="${2:?missing value for --version}"
        shift 2
        ;;
      *)
        echo "unknown argument: $1" >&2
        return 1
        ;;
    esac
  done

  if [[ "$(uname -s)" != "Darwin" ]]; then
    echo "Aerial Desktop installer requires macOS" >&2
    return 1
  fi

  local os_ver
  os_ver="$(sw_vers -productVersion)"
  local major minor
  IFS='.' read -r major minor _ <<< "${os_ver}"
  if (( major < 13 || (major == 13 && ${minor:-0} < 5) )); then
    echo "macOS 13.5 or newer is required (found ${os_ver})" >&2
    return 1
  fi

  local arch
  arch="$(uname -m)"
  case "${arch}" in
    arm64|x86_64) ;;
    *)
      echo "unsupported macOS architecture: ${arch}" >&2
      return 1
      ;;
  esac

  local rosetta_path="${AERIAL_ROSETTA_PATH:-/Library/Apple/usr/share/rosetta/rosetta}"
  if [[ "${arch}" == "arm64" && ! -e "${rosetta_path}" ]]; then
    softwareupdate --install-rosetta --agree-to-license
  fi

  local base_url="${AERIAL_RELEASE_URL:-https://github.com/azylman/aerial/releases/latest/download}"
  if [[ "${version}" != "latest" && -z "${AERIAL_RELEASE_URL:-}" ]]; then
    base_url="https://github.com/azylman/aerial/releases/download/${version}"
  fi

  local work_dir
  work_dir="$(mktemp -d)"
  trap 'rm -rf "${work_dir}"' RETURN

  local archive="Aerial-macos-${arch}.tar.gz"
  curl -fsSL "${base_url}/${archive}" -o "${work_dir}/${archive}"
  curl -fsSL "${base_url}/SHA256SUMS" -o "${work_dir}/SHA256SUMS"

  local expected
  expected="$(awk -v f="${archive}" '$2 == f {print $1}' "${work_dir}/SHA256SUMS")"
  if [[ -z "${expected}" ]]; then
    echo "checksum entry missing for ${archive}" >&2
    return 1
  fi
  echo "${expected}  ${work_dir}/${archive}" | shasum -a 256 -c -

  local install_dir="${AERIAL_INSTALL_DIR:-/Applications}"
  local app_dir="${install_dir}/Aerial.app"
  mkdir -p "${install_dir}"
  rm -rf "${app_dir}"
  tar -xzf "${work_dir}/${archive}" -C "${install_dir}"

  xattr -cr "${app_dir}"
  codesign --force --sign - \
    --entitlements "${app_dir}/Contents/Resources/entitlements-limactl.plist" \
    "${app_dir}/Contents/Resources/lima/bin/limactl"
  codesign --force --sign - "${app_dir}"

  if [[ -z "${AERIAL_SKIP_OPEN:-}" ]]; then
    open "${app_dir}"
  fi
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  install_macos "$@"
fi
