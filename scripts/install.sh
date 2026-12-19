#!/usr/bin/env bash
set -euo pipefail

install_dispatch() {
  local os base_url script_url
  os="$(uname -s)"
  base_url="${AERIAL_INSTALL_BASE_URL:-https://aerial.zylman.com}"
  base_url="${base_url%/}"

  case "${os}" in
    Darwin)
      script_url="${base_url}/install-macos.sh"
      ;;
    Linux)
      script_url="${base_url}/install-linux.sh"
      ;;
    *)
      printf 'Unsupported OS: %s\n' "${os}" >&2
      printf 'Supported platforms: macOS (Darwin), Linux, and Windows.\n' >&2
      printf 'Windows users: run this in PowerShell instead:\n' >&2
      printf '  irm https://aerial.zylman.com/install.ps1 | iex\n' >&2
      return 1
      ;;
  esac

  local script_body
  if [[ "${script_url}" == https://* ]]; then
    script_body="$(curl --proto '=https' --tlsv1.2 -fsSL "${script_url}")"
  else
    script_body="$(curl -fsSL "${script_url}")"
  fi

  bash -s -- ${@+"$@"} <<< "${script_body}"
}

if [[ -z "${BASH_SOURCE[0]:-}" || "${BASH_SOURCE[0]:-}" == "$0" ]]; then
  install_dispatch "$@"
fi
