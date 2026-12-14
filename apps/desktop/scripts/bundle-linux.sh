#!/usr/bin/env bash
set -euo pipefail

LIMA_VERSION="2.3.1"
LIMA_SHA256_X86_64="7689effbf7725295236084c620d8f6c53e3a5a8d262f14c92fd2e19459e51f13"
LIMA_SHA256_ARM64="95860913c46c8e6be92c56fa12e878fd81d37f072edae4456bde10433146e1fc"

bundle_linux() {
  local arch="${1:-$(uname -m)}"
  local out_dir="${2:-apps/desktop/dist}"
  local version="${AERIAL_VERSION:-0.1.0}"
  local goarch lima_arch out_arch lima_sha

  case "${arch}" in
    x86_64|amd64)
      goarch="amd64"
      lima_arch="x86_64"
      out_arch="x86_64"
      lima_sha="${LIMA_SHA256_X86_64}"
      ;;
    arm64|aarch64)
      goarch="arm64"
      lima_arch="aarch64"
      out_arch="arm64"
      lima_sha="${LIMA_SHA256_ARM64}"
      ;;
    *)
      echo "unsupported architecture: ${arch}" >&2
      return 1
      ;;
  esac

  local root_dir
  root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
  local desktop_dir="${root_dir}/apps/desktop"
  local abs_out="${out_dir}"
  [[ "${abs_out}" = /* ]] || abs_out="${root_dir}/${out_dir}"
  mkdir -p "${abs_out}"

  local work_dir
  work_dir="$(mktemp -d)"
  trap 'rm -rf "${work_dir}"' RETURN

  local stage_dir="${work_dir}/aerial"
  local lima_dir="${stage_dir}/lima"
  mkdir -p "${stage_dir}/bin" "${lima_dir}/bin" "${lima_dir}/share"

  (cd "${desktop_dir}" && \
    GOOS=linux GOARCH="${goarch}" CGO_ENABLED=0 \
    go build -ldflags "-s -w -X main.releaseVersion=${version}" \
      -o "${stage_dir}/bin/aerial" ./cmd/aerial)
  chmod 0755 "${stage_dir}/bin/aerial"

  local lima_tar="${work_dir}/lima-${LIMA_VERSION}-Linux-${lima_arch}.tar.gz"
  local lima_url="https://github.com/lima-vm/lima/releases/download/v${LIMA_VERSION}/lima-${LIMA_VERSION}-Linux-${lima_arch}.tar.gz"
  curl --proto '=https' --tlsv1.2 -fsSL "${lima_url}" -o "${lima_tar}"
  echo "${lima_sha}  ${lima_tar}" | sha256sum -c -

  local lima_extract="${work_dir}/lima-extract"
  mkdir -p "${lima_extract}"
  tar -xzf "${lima_tar}" -C "${lima_extract}"
  cp "${lima_extract}/bin/limactl" "${lima_dir}/bin/limactl"
  chmod 0755 "${lima_dir}/bin/limactl"
  cp -R "${lima_extract}/share/lima" "${lima_dir}/share/lima"

  local archive="Aerial-linux-${out_arch}.tar.gz"
  tar -czf "${abs_out}/${archive}" -C "${work_dir}" "aerial"
  (cd "${abs_out}" && sha256sum "${archive}" >> SHA256SUMS)
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  bundle_linux "$@"
fi
