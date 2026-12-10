#!/usr/bin/env bash
set -euo pipefail

resolve_desktop_release_tag() {
  printf '%s' "$1" | awk '
    {
      s = $0 "\n"; n = length(s)
      for (i = 1; i <= n; i++) {
        c = substr(s, i, 1)
        if (str) {
          if (esc) { if (d == 1) cur = cur c; esc = 0 }
          else if (c == "\\") { if (d == 1) cur = cur c; esc = 1 }
          else if (c == "\"") {
            str = 0
            if (d == 1) { if (ev) { if (k == "tag_name") tag = cur; ev = 0; k = "" } else k = cur }
          } else if (d == 1) cur = cur c
          continue
        }
        if (c == "\"") { str = 1; cur = "" }
        else if (c == "{") { if (d == 0) { tag = ""; dr = ""; pr = "" }; ev = 0; k = ""; vb = ""; d++ }
        else if (c == "}") {
          if (d == 1) {
            if (ev && vb != "") { if (k == "draft") dr = vb; else if (k == "prerelease") pr = vb }
            if (dr != "true" && pr != "true" && tag != "") {
              if (sv == "" && substr(tag, 1, 9) == "desktop/v") sv = tag
              else if (lg == "" && substr(tag, 1, 8) == "desktop-") lg = tag
            }
            ev = 0; k = ""; vb = ""
          }
          d--
        } else if (d == 1) {
          if (c == ":") { ev = 1; vb = "" }
          else if (c == ",") { if (ev && vb != "") { if (k == "draft") dr = vb; else if (k == "prerelease") pr = vb }; ev = 0; k = ""; vb = "" }
          else if (ev && c !~ /[ \t\r\n]/) vb = vb c
        }
      }
    }
    END { if (sv != "") print sv; else if (lg != "") print lg }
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
      local api_url="${AERIAL_RELEASES_API_URL:-https://api.github.com/repos/azylman/aerial/releases?per_page=50}"
      local resolved_version
      resolved_version="$(resolve_desktop_release_tag "$(curl -fsSL -H "Accept: application/vnd.github+json" "${api_url}")")"
      [[ -n "${resolved_version}" ]] || { echo "no published desktop release found at ${api_url}" >&2; return 1; }
      base_url="https://github.com/azylman/aerial/releases/download/${resolved_version}"
    else
      base_url="https://github.com/azylman/aerial/releases/download/${version}"
    fi
  fi
  local work_dir archive="Aerial-macos-${arch}.tar.gz"
  work_dir="$(mktemp -d)"; trap 'rm -rf "${work_dir}"' RETURN
  curl -fsSL "${base_url}/${archive}" -o "${work_dir}/${archive}"
  curl -fsSL "${base_url}/SHA256SUMS" -o "${work_dir}/SHA256SUMS"
  local expected
  expected="$(awk -v f="${archive}" '$2 == f {print $1}' "${work_dir}/SHA256SUMS")"
  [[ -n "${expected}" ]] || { echo "checksum entry missing for ${archive}" >&2; return 1; }
  echo "${expected}  ${work_dir}/${archive}" | shasum -a 256 -c -
  local install_dir="${AERIAL_INSTALL_DIR:-/Applications}"; local app_dir="${install_dir}/Aerial.app"
  mkdir -p "${install_dir}"; rm -rf "${app_dir}"; tar -xzf "${work_dir}/${archive}" -C "${install_dir}"
  xattr -cr "${app_dir}"
  codesign --force --sign - --entitlements "${app_dir}/Contents/Resources/entitlements-limactl.plist" \
    "${app_dir}/Contents/Resources/lima/bin/limactl"
  codesign --force --sign - "${app_dir}"
  [[ -n "${AERIAL_SKIP_OPEN:-}" ]] || open "${app_dir}"
  printf 'Installed Aerial.app to %s\nNext steps:\n' "${app_dir}"
  printf '  1. Click Start in Aerial to boot the local cluster.\n'
  printf '  2. Setup Wizard: http://127.0.0.1:30090/setup\n  3. Console: http://127.0.0.1:30080/console/\n'
}

if [[ -z "${BASH_SOURCE[0]:-}" || "${BASH_SOURCE[0]:-}" == "$0" ]]; then
  install_macos "$@"
fi
