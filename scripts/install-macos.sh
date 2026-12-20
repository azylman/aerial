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

install_macos() {
  local version="latest"
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --version) version="${2:?missing value for --version}"; shift 2 ;;
      *) echo "unknown argument: $1" >&2; return 1 ;;
    esac
  done
  [[ "$(uname -s)" == "Darwin" ]] || { echo "Aerial Desktop installer requires macOS" >&2; return 1; }
  local os_ver major minor
  os_ver="$(sw_vers -productVersion)"; IFS='.' read -r major minor _ <<< "${os_ver}"
  if (( major < 13 || (major == 13 && ${minor:-0} < 5) )); then
    echo "macOS 13.5 or newer is required (found ${os_ver})" >&2; return 1
  fi
  local arch; arch="$(uname -m)"
  case "${arch}" in
    arm64|x86_64) ;;
    *) echo "unsupported macOS architecture: ${arch}" >&2; return 1 ;;
  esac
  local rosetta_path="${AERIAL_ROSETTA_PATH:-/Library/Apple/usr/share/rosetta/rosetta}"
  if [[ "${arch}" == "arm64" && ! -e "${rosetta_path}" ]]; then
    softwareupdate --install-rosetta --agree-to-license
  fi
  local base_url="${AERIAL_RELEASE_URL:-}"
  if [[ -z "${base_url}" ]]; then
    if [[ "${version}" == "latest" ]]; then
      local feed_url="${AERIAL_RELEASES_FEED_URL:-https://github.com/azylman/aerial/releases.atom}"
      local resolved_version
      resolved_version="$(resolve_desktop_release_tag "$(curl --proto '=https' --tlsv1.2 -fsSL -H "Accept: application/atom+xml" "${feed_url}")")"
      [[ -n "${resolved_version}" ]] || { echo "no published desktop release found at ${feed_url}" >&2; return 1; }
      base_url="https://github.com/azylman/aerial/releases/download/${resolved_version}"
    else
      base_url="https://github.com/azylman/aerial/releases/download/${version}"
    fi
  fi
  local work_dir archive="Aerial-macos-${arch}.tar.gz"
  work_dir="$(mktemp -d)"; trap 'rm -rf "${work_dir}"' RETURN
  curl --proto '=https' --tlsv1.2 -fsSL "${base_url}/${archive}" -o "${work_dir}/${archive}"
  curl --proto '=https' --tlsv1.2 -fsSL "${base_url}/SHA256SUMS" -o "${work_dir}/SHA256SUMS"
  local expected
  expected="$(awk -v f="${archive}" '$2 == f {print $1}' "${work_dir}/SHA256SUMS")"
  [[ -n "${expected}" ]] || { echo "checksum entry missing for ${archive}" >&2; return 1; }
  echo "${expected}  ${work_dir}/${archive}" | shasum -a 256 -c -
  local install_dir="${AERIAL_INSTALL_DIR:-/Applications}" stage_dir backup_dir=""
  local app_dir="${install_dir}/Aerial.app"
  mkdir -p "${install_dir}"
  stage_dir="$(mktemp -d "${install_dir}/.aerial-app.XXXXXX")"
  if ! tar -xzf "${work_dir}/${archive}" -C "${stage_dir}" || [[ ! -d "${stage_dir}/Aerial.app" ]]; then
    rm -rf "${stage_dir}"; echo "failed to extract Aerial.app from ${archive}" >&2; return 1
  fi
  if [[ -e "${app_dir}" ]]; then
    backup_dir="${install_dir}/.Aerial.app.backup.$$"; rm -rf "${backup_dir}"; mv "${app_dir}" "${backup_dir}"
  fi
  if mv "${stage_dir}/Aerial.app" "${app_dir}" &&
    xattr -cr "${app_dir}" &&
    codesign --force --sign - --entitlements "${app_dir}/Contents/Resources/entitlements-limactl.plist" \
      "${app_dir}/Contents/Resources/lima/bin/limactl" &&
    codesign --force --sign - "${app_dir}"; then
    rm -rf "${stage_dir}"; [[ -z "${backup_dir}" ]] || rm -rf "${backup_dir}"
  else
    rm -rf "${app_dir}" "${stage_dir}"; [[ -z "${backup_dir}" ]] || mv "${backup_dir}" "${app_dir}"
    echo "failed to install Aerial.app to ${app_dir}" >&2; return 1
  fi
  [[ -n "${AERIAL_SKIP_OPEN:-}" ]] || open "${app_dir}"
  printf 'Installed Aerial.app to %s\nNext steps:\n' "${app_dir}"
  printf '  1. Click Start in Aerial to boot the local cluster.\n'
  printf '  2. Setup Wizard: http://127.0.0.1:30090/setup\n  3. Console: http://127.0.0.1:30080/console/\n'
}

if [[ -z "${BASH_SOURCE[0]:-}" || "${BASH_SOURCE[0]:-}" == "$0" ]]; then
  install_macos "$@"
fi
