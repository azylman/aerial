#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALLER="${SCRIPT_DIR}/install-linux.sh"
TMP_ROOT="$(mktemp -d)"; trap 'rm -rf "${TMP_ROOT}"' EXIT

setup_fixture() {
  local dir="$1" arch="${2:-x86_64}"
  mkdir -p "${dir}/bin" "${dir}/releases" "${dir}/share" "${dir}/userbin" \
    "${dir}/src/aerial/bin" "${dir}/src/aerial/lima/bin" "${dir}/src/aerial/lima/share/lima"
  printf '#!/bin/sh\necho aerial\n' > "${dir}/src/aerial/bin/aerial"
  printf '#!/bin/sh\necho limactl\n' > "${dir}/src/aerial/lima/bin/limactl"
  chmod +x "${dir}/src/aerial/bin/aerial" "${dir}/src/aerial/lima/bin/limactl"
  tar -czf "${dir}/releases/Aerial-linux-${arch}.tar.gz" -C "${dir}/src" aerial
  printf '%s  Aerial-linux-%s.tar.gz\n' "$(sha256sum "${dir}/releases/Aerial-linux-${arch}.tar.gz" | awk '{print $1}')" "${arch}" > "${dir}/releases/SHA256SUMS"
  touch "${dir}/kvm" "${dir}/AAVMF_CODE.fd"; chmod 0666 "${dir}/kvm"
  printf '#!/usr/bin/env bash\nif [[ "${1:-}" == "-s" ]]; then echo "${MOCK_OS:-Linux}"; else echo "${MOCK_ARCH:-x86_64}"; fi\n' > "${dir}/bin/uname"
  cat > "${dir}/bin/curl" <<EOF
#!/usr/bin/env bash
out=""; url=""
while [[ \$# -gt 0 ]]; do
  case "\$1" in -o) out="\$2"; shift 2;; -H|--proto) shift 2;; -*) shift;; *) url="\$1"; shift;; esac
done
echo "\${url}" >> "${dir}/curl_urls.log"
if [[ -n "\${AERIAL_RELEASES_FEED_URL:-}" && "\${url}" == "\${AERIAL_RELEASES_FEED_URL}" ]]; then cat "${dir}/releases.atom"; exit 0; fi
cp "${dir}/releases/\$(basename "\${url}")" "\${out}"
EOF
  for cmd in qemu-system-x86_64 qemu-system-aarch64 qemu-img ssh; do printf '#!/usr/bin/env bash\nexit 0\n' > "${dir}/bin/${cmd}"; done
  chmod +x "${dir}/bin/"*
}

# 1. Happy path on x86_64 (bin_dir in PATH -> no PATH warning).
T1="${TMP_ROOT}/t1"; setup_fixture "${T1}" "x86_64"
out="$(PATH="${T1}/bin:${T1}/userbin:${PATH}" AERIAL_KVM_PATH="${T1}/kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T1}/share/aerial-cli" AERIAL_BIN_DIR="${T1}/userbin" bash "${INSTALLER}")"
[[ -x "${T1}/share/aerial-cli/bin/aerial" && -x "${T1}/share/aerial-cli/lima/bin/limactl" ]]
[[ "$(readlink "${T1}/userbin/aerial")" == "${T1}/share/aerial-cli/bin/aerial" ]]
grep -q "aerial up" <<< "${out}"; grep -q "aerial service install" <<< "${out}"
if grep -q "is not in your PATH" <<< "${out}"; then exit 1; fi

# 2. aarch64 -> arm64 normalization + UEFI firmware check (success & missing).
T2="${TMP_ROOT}/t2"; setup_fixture "${T2}" "arm64"
PATH="${T2}/bin:${T2}/userbin:${PATH}" MOCK_ARCH="aarch64" AERIAL_KVM_PATH="${T2}/kvm" AERIAL_UEFI_PATH="${T2}/AAVMF_CODE.fd" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T2}/share/aerial-cli" AERIAL_BIN_DIR="${T2}/userbin" bash "${INSTALLER}" >/dev/null
[[ -x "${T2}/share/aerial-cli/bin/aerial" ]]
T2B="${TMP_ROOT}/t2b"; setup_fixture "${T2B}" "arm64"
if err="$(PATH="${T2B}/bin:${PATH}" MOCK_ARCH="aarch64" AERIAL_KVM_PATH="${T2B}/kvm" AERIAL_UEFI_PATH="${T2B}/missing-uefi.fd" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T2B}/share/aerial-cli" AERIAL_BIN_DIR="${T2B}/userbin" bash "${INSTALLER}" 2>&1)"; then exit 1; fi
grep -q "UEFI firmware" <<< "${err}"; [[ ! -e "${T2B}/curl_urls.log" ]]

# 3. Missing /dev/kvm reports distinct non-KVM VPS message without side effects.
T3="${TMP_ROOT}/t3"; setup_fixture "${T3}" "x86_64"
if err="$(PATH="${T3}/bin:${PATH}" AERIAL_KVM_PATH="${T3}/missing-kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T3}/share/aerial-cli" AERIAL_BIN_DIR="${T3}/userbin" bash "${INSTALLER}" 2>&1)"; then exit 1; fi
grep -q "non-KVM VPS" <<< "${err}"; [[ ! -e "${T3}/curl_urls.log" && ! -e "${T3}/share/aerial-cli" ]]

# 4. Unreadable /dev/kvm reports kvm group hint without side effects.
T4="${TMP_ROOT}/t4"; setup_fixture "${T4}" "x86_64"; chmod 0000 "${T4}/kvm"
if err="$(PATH="${T4}/bin:${PATH}" AERIAL_KVM_PATH="${T4}/kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T4}/share/aerial-cli" AERIAL_BIN_DIR="${T4}/userbin" bash "${INSTALLER}" 2>&1)"; then chmod 0600 "${T4}/kvm"; exit 1; fi
chmod 0600 "${T4}/kvm"; grep -q "usermod -aG kvm" <<< "${err}"; [[ ! -e "${T4}/curl_urls.log" && ! -e "${T4}/share/aerial-cli" ]]

# 5. Missing qemu-system-x86_64 fails preflight without downloading.
T5="${TMP_ROOT}/t5"; setup_fixture "${T5}" "x86_64"; rm -f "${T5}/bin/qemu-system-x86_64"; MIN_BIN="${T5}/minbin"; mkdir -p "${MIN_BIN}"
for tool in bash awk tar mktemp sha256sum mkdir mv rm ln dirname cat cp basename; do ln -s "$(command -v "${tool}")" "${MIN_BIN}/${tool}"; done
if err="$(PATH="${T5}/bin:${MIN_BIN}" AERIAL_KVM_PATH="${T5}/kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T5}/share/aerial-cli" AERIAL_BIN_DIR="${T5}/userbin" bash "${INSTALLER}" 2>&1)"; then exit 1; fi
grep -q "missing required dependency: qemu-system-x86_64" <<< "${err}"; [[ ! -e "${T5}/curl_urls.log" ]]

# 6. Checksum mismatch fails cleanly without modifying install_dir.
T6="${TMP_ROOT}/t6"; setup_fixture "${T6}" "x86_64"
printf '0000000000000000000000000000000000000000000000000000000000000000  Aerial-linux-x86_64.tar.gz\n' > "${T6}/releases/SHA256SUMS"
if PATH="${T6}/bin:${PATH}" AERIAL_KVM_PATH="${T6}/kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T6}/share/aerial-cli" AERIAL_BIN_DIR="${T6}/userbin" bash "${INSTALLER}" 2>/dev/null; then exit 1; fi
[[ ! -e "${T6}/share/aerial-cli" ]]

# 7. Atom feed resolution selects desktop/v0.1.0 while skipping vm/v0.1.0 and prereleases.
T7="${TMP_ROOT}/t7"; setup_fixture "${T7}" "x86_64"
printf '<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.2.0-rc.1</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.1.0</id></entry></feed>\n' > "${T7}/releases.atom"
PATH="${T7}/bin:${T7}/userbin:${PATH}" AERIAL_KVM_PATH="${T7}/kvm" AERIAL_RELEASES_FEED_URL="https://github.example.test/releases.atom" AERIAL_INSTALL_DIR="${T7}/share/aerial-cli" AERIAL_BIN_DIR="${T7}/userbin" bash "${INSTALLER}" --version latest >/dev/null
grep -q "^https://github.com/azylman/aerial/releases/download/desktop/v0.1.0/Aerial-linux-x86_64.tar.gz$" "${T7}/curl_urls.log"

# 8. Explicit --version desktop/v0.1.0 bypasses the Atom feed.
T8="${TMP_ROOT}/t8"; setup_fixture "${T8}" "x86_64"; printf '<feed/>' > "${T8}/releases.atom"
PATH="${T8}/bin:${T8}/userbin:${PATH}" AERIAL_KVM_PATH="${T8}/kvm" AERIAL_RELEASES_FEED_URL="https://github.example.test/releases.atom" AERIAL_INSTALL_DIR="${T8}/share/aerial-cli" AERIAL_BIN_DIR="${T8}/userbin" bash "${INSTALLER}" --version desktop/v0.1.0 >/dev/null
if grep -q "github.example.test" "${T8}/curl_urls.log"; then exit 1; fi
grep -q "^https://github.com/azylman/aerial/releases/download/desktop/v0.1.0/Aerial-linux-x86_64.tar.gz$" "${T8}/curl_urls.log"

# 9. Running via piped stdin (curl ... | bash) where BASH_SOURCE is unset succeeds.
T9="${TMP_ROOT}/t9"; setup_fixture "${T9}" "x86_64"
out="$(PATH="${T9}/bin:${T9}/userbin:${PATH}" AERIAL_KVM_PATH="${T9}/kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T9}/share/aerial-cli" AERIAL_BIN_DIR="${T9}/userbin" bash < "${INSTALLER}")"
[[ -x "${T9}/share/aerial-cli/bin/aerial" ]]; grep -q "aerial up" <<< "${out}"

# 10. PATH warning emitted when bin_dir is not in PATH.
T10="${TMP_ROOT}/t10"; setup_fixture "${T10}" "x86_64"
out="$(PATH="${T10}/bin:${PATH}" AERIAL_KVM_PATH="${T10}/kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T10}/share/aerial-cli" AERIAL_BIN_DIR="${T10}/userbin" bash "${INSTALLER}")"
grep -q "Warning: ${T10}/userbin is not in your PATH" <<< "${out}"

# 11. Refuse to overwrite unrelated non-empty install_dir; allow upgrade over existing Aerial CLI install.
T11="${TMP_ROOT}/t11"; setup_fixture "${T11}" "x86_64"; mkdir -p "${T11}/unrelated"; echo "keep" > "${T11}/unrelated/important.txt"
if err="$(PATH="${T11}/bin:${T11}/userbin:${PATH}" AERIAL_KVM_PATH="${T11}/kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T11}/unrelated" AERIAL_BIN_DIR="${T11}/userbin" bash "${INSTALLER}" 2>&1)"; then exit 1; fi
grep -q "refusing to overwrite" <<< "${err}"; [[ "$(cat "${T11}/unrelated/important.txt")" == "keep" ]]
touch "${T1}/share/aerial-cli/.stale"
PATH="${T1}/bin:${T1}/userbin:${PATH}" AERIAL_KVM_PATH="${T1}/kvm" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T1}/share/aerial-cli" AERIAL_BIN_DIR="${T1}/userbin" bash "${INSTALLER}" >/dev/null
[[ ! -e "${T1}/share/aerial-cli/.stale" && -x "${T1}/share/aerial-cli/bin/aerial" ]]

echo "PASS: install-linux_test.sh"
