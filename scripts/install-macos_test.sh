#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALLER="${SCRIPT_DIR}/install-macos.sh"

TMP_ROOT="$(mktemp -d)"
trap 'rm -rf "${TMP_ROOT}"' EXIT

setup_fixture() {
  local dir="$1"
  mkdir -p "${dir}/bin" "${dir}/releases" "${dir}/apps"
  mkdir -p "${dir}/src/Aerial.app/Contents/MacOS" \
    "${dir}/src/Aerial.app/Contents/Resources/lima/bin"
  printf '#!/bin/sh\n' > "${dir}/src/Aerial.app/Contents/MacOS/Aerial"
  printf '#!/bin/sh\n' > "${dir}/src/Aerial.app/Contents/Resources/lima/bin/limactl"
  printf '<plist/>\n' > "${dir}/src/Aerial.app/Contents/Resources/entitlements-limactl.plist"
  tar -czf "${dir}/releases/Aerial-macos-arm64.tar.gz" -C "${dir}/src" Aerial.app
  local sha
  sha="$(sha256sum "${dir}/releases/Aerial-macos-arm64.tar.gz" | awk '{print $1}')"
  printf '%s  Aerial-macos-arm64.tar.gz\n' "${sha}" > "${dir}/releases/SHA256SUMS"

  cat > "${dir}/bin/uname" <<'EOF'
#!/usr/bin/env bash
if [[ "${1:-}" == "-s" ]]; then echo "${MOCK_OS:-Darwin}"; else echo "${MOCK_ARCH:-arm64}"; fi
EOF
  cat > "${dir}/bin/sw_vers" <<'EOF'
#!/usr/bin/env bash
echo "${MOCK_SW_VERS:-15.0}"
EOF
  cat > "${dir}/bin/curl" <<EOF
#!/usr/bin/env bash
url="\$2"; out="\$4"; cp "${dir}/releases/\$(basename "\${url}")" "\${out}"
EOF
  cat > "${dir}/bin/shasum" <<'EOF'
#!/usr/bin/env bash
sha256sum -c -
EOF
  for cmd in softwareupdate xattr codesign open; do
    printf '#!/usr/bin/env bash\necho "%s $*" >> "%s/calls.log"\n' "${cmd}" "${dir}" > "${dir}/bin/${cmd}"
  done
  chmod +x "${dir}/bin/"*
}

# 1. Happy path on arm64 with Rosetta install and two-step ad-hoc codesign.
T1="${TMP_ROOT}/t1"
setup_fixture "${T1}"
PATH="${T1}/bin:${PATH}" AERIAL_RELEASE_URL="https://example.test" \
  AERIAL_INSTALL_DIR="${T1}/apps" AERIAL_ROSETTA_PATH="${T1}/missing-rosetta" \
  bash "${INSTALLER}"

grep -q "^softwareupdate --install-rosetta --agree-to-license$" "${T1}/calls.log"
grep -q "^xattr -cr ${T1}/apps/Aerial.app$" "${T1}/calls.log"
grep -q "^codesign --force --sign - --entitlements .*entitlements-limactl.plist .*limactl$" "${T1}/calls.log"
grep -q "^codesign --force --sign - ${T1}/apps/Aerial.app$" "${T1}/calls.log"
grep -q "^open ${T1}/apps/Aerial.app$" "${T1}/calls.log"
if grep -q -- "--deep" "${T1}/calls.log"; then
  echo "FAIL: codesign must never use --deep" >&2; exit 1
fi

# 2. Reject macOS < 13.5 without side effects.
T2="${TMP_ROOT}/t2"; setup_fixture "${T2}"
if err="$(PATH="${T2}/bin:${PATH}" MOCK_SW_VERS="13.4" AERIAL_RELEASE_URL="https://example.test" \
  AERIAL_INSTALL_DIR="${T2}/apps" AERIAL_ROSETTA_PATH="${T2}/missing-rosetta" bash "${INSTALLER}" 2>&1)"; then
  echo "FAIL: expected macOS 13.4 to be rejected" >&2; exit 1
fi
grep -q "macOS 13.5 or newer is required" <<< "${err}"
[[ ! -e "${T2}/calls.log" && ! -e "${T2}/apps/Aerial.app" ]]

# 3. Reject unsupported architecture without side effects.
T3="${TMP_ROOT}/t3"; setup_fixture "${T3}"
if err="$(PATH="${T3}/bin:${PATH}" MOCK_ARCH="i386" AERIAL_RELEASE_URL="https://example.test" \
  AERIAL_INSTALL_DIR="${T3}/apps" AERIAL_ROSETTA_PATH="${T3}/missing-rosetta" bash "${INSTALLER}" 2>&1)"; then
  echo "FAIL: expected i386 to be rejected" >&2; exit 1
fi
grep -q "unsupported macOS architecture: i386" <<< "${err}"
[[ ! -e "${T3}/calls.log" && ! -e "${T3}/apps/Aerial.app" ]]

# 4. Reject checksum mismatch.
T4="${TMP_ROOT}/t4"
setup_fixture "${T4}"
printf '0000000000000000000000000000000000000000000000000000000000000000  Aerial-macos-arm64.tar.gz\n' \
  > "${T4}/releases/SHA256SUMS"
if PATH="${T4}/bin:${PATH}" AERIAL_RELEASE_URL="https://example.test" \
  AERIAL_INSTALL_DIR="${T4}/apps" AERIAL_ROSETTA_PATH="${T4}/missing-rosetta" \
  bash "${INSTALLER}" 2>/dev/null; then
  echo "FAIL: expected checksum mismatch to fail" >&2; exit 1
fi

echo "PASS: install-macos_test.sh"
