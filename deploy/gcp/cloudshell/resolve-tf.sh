#!/usr/bin/env bash
set -euo pipefail

resolve_tf_bin() {
  local tf_ver="" major=0 minor=0 arch="" expected_sha="" dl_dir=""
  local tofu_version="1.13.11" tofu_bin="${HOME}/.local/bin/tofu"

  if command -v terraform >/dev/null 2>&1; then
    tf_ver="$(terraform version 2>/dev/null | head -n1 || true)"
    if [[ "${tf_ver}" =~ ^Terraform\ v([0-9]+)\.([0-9]+) ]]; then
      major="${BASH_REMATCH[1]}"
      minor="${BASH_REMATCH[2]}"
      if (( major > 1 || (major == 1 && minor >= 5) )); then
        command -v terraform
        return 0
      fi
    fi
  fi

  if command -v tofu >/dev/null 2>&1; then
    command -v tofu
    return 0
  fi
  if [[ -x "${tofu_bin}" ]]; then
    echo "${tofu_bin}"
    return 0
  fi

  if [[ "$(uname -s)" != "Linux" ]]; then
    echo "Missing terraform (>= 1.5.0) or tofu; install OpenTofu or Terraform and re-run." >&2
    return 1
  fi
  case "$(uname -m)" in
    x86_64) arch="amd64"; expected_sha="a1a6709a90d0e83a8ad8108df9a1aeec7e9d33127670e5a4ccbe244125a79e44" ;;
    aarch64|arm64) arch="arm64"; expected_sha="f161e2190a1b1c743748bc73acb2a0d9f139e01334d10fbf5213ced0cf7484aa" ;;
    *) echo "Unsupported architecture $(uname -m) for automatic OpenTofu install." >&2; return 1 ;;
  esac

  echo "Installing OpenTofu v${tofu_version} (${arch}) to ${tofu_bin}..." >&2
  dl_dir="$(mktemp -d)"
  if ! (
    set -euo pipefail
    curl -fsSL -o "${dl_dir}/tofu.tar.gz" "https://github.com/opentofu/opentofu/releases/download/v${tofu_version}/tofu_${tofu_version}_linux_${arch}.tar.gz"
    printf '%s  %s\n' "${expected_sha}" "${dl_dir}/tofu.tar.gz" | sha256sum -c - >&2
    mkdir -p "$(dirname "${tofu_bin}")"
    tar -xzf "${dl_dir}/tofu.tar.gz" -C "${dl_dir}" tofu
    install -m 0755 "${dl_dir}/tofu" "${tofu_bin}"
  ); then
    rm -rf "${dl_dir}"
    echo "Failed to install OpenTofu v${tofu_version}." >&2
    return 1
  fi
  rm -rf "${dl_dir}"
  echo "${tofu_bin}"
}

resolve_tf_bin "$@"
