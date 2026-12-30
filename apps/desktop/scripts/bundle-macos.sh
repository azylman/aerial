#!/usr/bin/env bash
set -euo pipefail

LIMA_VERSION="2.3.1"
LIMA_SHA256_ARM64="79d2b6c357cfd1c4a93ead440d7f545c5b5e159d1c2090c4a2b418cfa4198bc1"
LIMA_SHA256_X86_64="56a2c9f6a78267d333ebd48da3e254898dc5dce81eb16757e8908404de909baf"

bundle_macos() {
  local arch="${1:-$(uname -m)}"
  local out_dir="${2:-apps/desktop/dist}"
  local version="${AERIAL_VERSION:-0.1.0}"
  local goarch lima_sha

  case "${arch}" in
    arm64) goarch="arm64"; lima_sha="${LIMA_SHA256_ARM64}" ;;
    x86_64) goarch="amd64"; lima_sha="${LIMA_SHA256_X86_64}" ;;
    *) echo "unsupported architecture: ${arch}" >&2; return 1 ;;
  esac

  local root_dir
  root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
  local desktop_dir="${root_dir}/apps/desktop"
  local darwin_dir="${desktop_dir}/build/darwin"
  local abs_out="${out_dir}"
  [[ "${abs_out}" = /* ]] || abs_out="${root_dir}/${out_dir}"
  mkdir -p "${abs_out}"

  local work_dir
  work_dir="$(mktemp -d)"
  trap 'rm -rf "${work_dir}"' RETURN

  local pnpm_cmd=(npx --yes pnpm@latest-10)
  if command -v pnpm >/dev/null 2>&1; then
    pnpm_cmd=(pnpm)
  fi
  (cd "${root_dir}" && "${pnpm_cmd[@]}" install --frozen-lockfile --filter aerial-desktop-ui... && "${pnpm_cmd[@]}" --filter aerial-desktop-ui build)

  local app_dir="${work_dir}/Aerial.app"
  local lima_dir="${app_dir}/Contents/Resources/lima"
  mkdir -p "${app_dir}/Contents/MacOS" "${lima_dir}"

  (cd "${desktop_dir}" && \
    GOOS=darwin GOARCH="${goarch}" CGO_ENABLED=1 \
    go build -tags "production,private_mac_apis" \
      -ldflags "-s -w -X main.releaseVersion=${version}" \
      -o "${app_dir}/Contents/MacOS/Aerial" .)

  cp "${darwin_dir}/Info.plist" "${app_dir}/Contents/Info.plist"
  local plist_version="${version#v}"
  [[ -z "${plist_version}" || "${plist_version}" == "dev" ]] && plist_version="0.1.0"
  /usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString ${plist_version}" "${app_dir}/Contents/Info.plist"
  /usr/libexec/PlistBuddy -c "Set :CFBundleVersion ${plist_version}" "${app_dir}/Contents/Info.plist"
  cp "${darwin_dir}/entitlements-limactl.plist" \
    "${app_dir}/Contents/Resources/entitlements-limactl.plist"

  local icon_src="${darwin_dir}/appicon-1024.png" iconset_dir="${work_dir}/AppIcon.iconset"
  [[ -f "${icon_src}" ]] || { echo "missing app icon: ${icon_src}" >&2; return 1; }
  mkdir -p "${iconset_dir}"
  local spec
  for spec in 16:icon_16x16.png 32:icon_16x16@2x.png 32:icon_32x32.png 64:icon_32x32@2x.png \
    128:icon_128x128.png 256:icon_128x128@2x.png 256:icon_256x256.png 512:icon_256x256@2x.png \
    512:icon_512x512.png 1024:icon_512x512@2x.png; do
    sips -z "${spec%%:*}" "${spec%%:*}" "${icon_src}" --out "${iconset_dir}/${spec#*:}" >/dev/null
  done
  iconutil -c icns "${iconset_dir}" -o "${app_dir}/Contents/Resources/AppIcon.icns"

  local lima_tar="${work_dir}/lima-${LIMA_VERSION}-Darwin-${arch}.tar.gz"
  local lima_url="https://github.com/lima-vm/lima/releases/download/v${LIMA_VERSION}/lima-${LIMA_VERSION}-Darwin-${arch}.tar.gz"
  curl -fsSL "${lima_url}" -o "${lima_tar}"
  echo "${lima_sha}  ${lima_tar}" | shasum -a 256 -c -

  local lima_extract="${work_dir}/lima-extract"
  mkdir -p "${lima_extract}"
  tar -xzf "${lima_tar}" -C "${lima_extract}"
  mkdir -p "${lima_dir}/bin" "${lima_dir}/share"
  cp "${lima_extract}/bin/limactl" "${lima_dir}/bin/limactl"
  chmod 0755 "${lima_dir}/bin/limactl"
  cp -R "${lima_extract}/share/lima" "${lima_dir}/share/lima"

  local entitlements="${darwin_dir}/entitlements-limactl.plist"
  local limactl="${lima_dir}/bin/limactl"
  codesign --force --sign - --entitlements "${entitlements}" "${limactl}"
  codesign -d --entitlements - "${limactl}" 2>&1 | grep -q "com.apple.security.virtualization"
  codesign --force --sign - "${app_dir}"

  local archive="Aerial-macos-${arch}.tar.gz"
  tar -czf "${abs_out}/${archive}" -C "${work_dir}" "Aerial.app"
  (cd "${abs_out}" && shasum -a 256 "${archive}" >> SHA256SUMS)
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  bundle_macos "$@"
fi
