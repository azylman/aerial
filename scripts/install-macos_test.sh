#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALLER="${SCRIPT_DIR}/install-macos.sh"
TMP_ROOT="$(mktemp -d)"; trap 'rm -rf "${TMP_ROOT}"' EXIT

setup_fixture() {
  local dir="$1"
  mkdir -p "${dir}/bin" "${dir}/releases" "${dir}/apps" \
    "${dir}/src/Aerial.app/Contents/MacOS" "${dir}/src/Aerial.app/Contents/Resources/lima/bin"
  printf '#!/bin/sh\n' > "${dir}/src/Aerial.app/Contents/MacOS/Aerial"
  printf '#!/bin/sh\n' > "${dir}/src/Aerial.app/Contents/Resources/lima/bin/limactl"
  printf '<plist/>\n' > "${dir}/src/Aerial.app/Contents/Resources/entitlements-limactl.plist"
  tar -czf "${dir}/releases/Aerial-macos-arm64.tar.gz" -C "${dir}/src" Aerial.app
  printf '%s  Aerial-macos-arm64.tar.gz\n' "$(sha256sum "${dir}/releases/Aerial-macos-arm64.tar.gz" | awk '{print $1}')" > "${dir}/releases/SHA256SUMS"
  printf '#!/usr/bin/env bash\nif [[ "${1:-}" == "-s" ]]; then echo "${MOCK_OS:-Darwin}"; else echo "${MOCK_ARCH:-arm64}"; fi\n' > "${dir}/bin/uname"
  printf '#!/usr/bin/env bash\necho "${MOCK_SW_VERS:-15.0}"\n' > "${dir}/bin/sw_vers"
  printf '#!/usr/bin/env bash\nsha256sum -c -\n' > "${dir}/bin/shasum"
  cat > "${dir}/bin/curl" <<EOF
#!/usr/bin/env bash
out=""; url=""
while [[ \$# -gt 0 ]]; do
  case "\$1" in -o) out="\$2"; shift 2;; -H|--proto) echo "flag:\$1=\$2" >> "${dir}/curl_args.log"; shift 2;; --tlsv1.2) echo "flag:\$1" >> "${dir}/curl_args.log"; shift;; -*) shift;; *) url="\$1"; shift;; esac
done
echo "\${url}" >> "${dir}/curl_urls.log"
if [[ -n "\${AERIAL_RELEASES_FEED_URL:-}" && "\${url}" == "\${AERIAL_RELEASES_FEED_URL}" ]]; then cat "${dir}/releases.atom"; exit 0; fi
cp "${dir}/releases/\$(basename "\${url}")" "\${out}"
EOF
  for cmd in softwareupdate xattr codesign open; do
    printf '#!/usr/bin/env bash\necho "%s $*" >> "%s/calls.log"\n' "${cmd}" "${dir}" > "${dir}/bin/${cmd}"
  done
  chmod +x "${dir}/bin/"*
}

# 1. Happy path on arm64 with Rosetta install and two-step ad-hoc codesign.
T1="${TMP_ROOT}/t1"; setup_fixture "${T1}"
out="$(PATH="${T1}/bin:${PATH}" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T1}/apps" AERIAL_ROSETTA_PATH="${T1}/missing-rosetta" bash "${INSTALLER}")"
grep -q "^softwareupdate --install-rosetta --agree-to-license$" "${T1}/calls.log"
grep -q "^xattr -cr ${T1}/apps/Aerial.app$" "${T1}/calls.log"
grep -q "^codesign --force --sign - --entitlements .*entitlements-limactl.plist .*limactl$" "${T1}/calls.log"
grep -q "^codesign --force --sign - ${T1}/apps/Aerial.app$" "${T1}/calls.log"
grep -q "^open ${T1}/apps/Aerial.app$" "${T1}/calls.log"
grep -q "${T1}/apps/Aerial.app" <<< "${out}"
grep -q "^flag:--proto==https$" "${T1}/curl_args.log"; grep -q "^flag:--tlsv1.2$" "${T1}/curl_args.log"
grep -q "http://127.0.0.1:30090/setup" <<< "${out}"; grep -q "http://127.0.0.1:30080/console/" <<< "${out}"

# 2. Reject macOS < 13.5 without side effects.
T2="${TMP_ROOT}/t2"; setup_fixture "${T2}"
if err="$(PATH="${T2}/bin:${PATH}" MOCK_SW_VERS="13.4" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T2}/apps" AERIAL_ROSETTA_PATH="${T2}/missing-rosetta" bash "${INSTALLER}" 2>&1)"; then exit 1; fi
grep -q "macOS 13.5 or newer is required" <<< "${err}"; [[ ! -e "${T2}/calls.log" && ! -e "${T2}/apps/Aerial.app" ]]

# 3. Reject unsupported architecture without side effects.
T3="${TMP_ROOT}/t3"; setup_fixture "${T3}"
if err="$(PATH="${T3}/bin:${PATH}" MOCK_ARCH="i386" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T3}/apps" AERIAL_ROSETTA_PATH="${T3}/missing-rosetta" bash "${INSTALLER}" 2>&1)"; then exit 1; fi
grep -q "unsupported macOS architecture: i386" <<< "${err}"; [[ ! -e "${T3}/calls.log" && ! -e "${T3}/apps/Aerial.app" ]]

# 4. Reject checksum mismatch.
T4="${TMP_ROOT}/t4"; setup_fixture "${T4}"
printf '0000000000000000000000000000000000000000000000000000000000000000  Aerial-macos-arm64.tar.gz\n' > "${T4}/releases/SHA256SUMS"
if PATH="${T4}/bin:${PATH}" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T4}/apps" AERIAL_ROSETTA_PATH="${T4}/missing-rosetta" bash "${INSTALLER}" 2>/dev/null; then exit 1; fi

# 5. --version latest selects desktop/v0.1.0 while skipping vm/v0.1.0 and prereleases.
T5="${TMP_ROOT}/t5"; setup_fixture "${T5}"; touch "${T5}/rosetta"
printf '<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.2.0-rc.1</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.1.0</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop-20261209-191529</id></entry></feed>\n' > "${T5}/releases.atom"
out="$(PATH="${T5}/bin:${PATH}" AERIAL_RELEASES_FEED_URL="https://github.example.test/releases.atom" AERIAL_INSTALL_DIR="${T5}/apps" AERIAL_ROSETTA_PATH="${T5}/rosetta" AERIAL_SKIP_OPEN=1 bash "${INSTALLER}" --version latest)"
grep -q "^flag:--proto==https$" "${T5}/curl_args.log"; grep -q "^flag:--tlsv1.2$" "${T5}/curl_args.log"
grep -q "http://127.0.0.1:30090/setup" <<< "${out}"; grep -q "http://127.0.0.1:30080/console/" <<< "${out}"
grep -q "^https://github.example.test/releases.atom$" "${T5}/curl_urls.log"
grep -q "^https://github.com/azylman/aerial/releases/download/desktop/v0.1.0/Aerial-macos-arm64.tar.gz$" "${T5}/curl_urls.log"
grep -q "^https://github.com/azylman/aerial/releases/download/desktop/v0.1.0/SHA256SUMS$" "${T5}/curl_urls.log"

# 6. --version latest falls back to legacy desktop-* when no desktop/v* exists.
T6="${TMP_ROOT}/t6"; setup_fixture "${T6}"; touch "${T6}/rosetta"
printf '<feed><entry><id>tag:github.com,2008:Repository/1348066760/vm-20261209-234509</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop-20261209-191529</id></entry></feed>' > "${T6}/releases.atom"
PATH="${T6}/bin:${PATH}" AERIAL_RELEASES_FEED_URL="https://github.example.test/releases.atom" AERIAL_INSTALL_DIR="${T6}/apps" AERIAL_ROSETTA_PATH="${T6}/rosetta" AERIAL_SKIP_OPEN=1 bash "${INSTALLER}" --version latest
grep -q "^https://github.com/azylman/aerial/releases/download/desktop-20261209-191529/Aerial-macos-arm64.tar.gz$" "${T6}/curl_urls.log"

# 7. Explicit --version desktop/v0.1.0 bypasses the Atom feed.
T7="${TMP_ROOT}/t7"; setup_fixture "${T7}"; touch "${T7}/rosetta"; printf '<feed/>' > "${T7}/releases.atom"
PATH="${T7}/bin:${PATH}" AERIAL_RELEASES_FEED_URL="https://github.example.test/releases.atom" AERIAL_INSTALL_DIR="${T7}/apps" AERIAL_ROSETTA_PATH="${T7}/rosetta" AERIAL_SKIP_OPEN=1 bash "${INSTALLER}" --version desktop/v0.1.0
if grep -q "github.example.test" "${T7}/curl_urls.log"; then exit 1; fi
grep -q "^https://github.com/azylman/aerial/releases/download/desktop/v0.1.0/Aerial-macos-arm64.tar.gz$" "${T7}/curl_urls.log"

# 8. Fail cleanly when no matching desktop release is present.
T8="${TMP_ROOT}/t8"; setup_fixture "${T8}"; touch "${T8}/rosetta"
printf '<feed><entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0</id></entry><entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.1.0-rc.1</id></entry></feed>' > "${T8}/releases.atom"
if err="$(PATH="${T8}/bin:${PATH}" AERIAL_RELEASES_FEED_URL="https://github.example.test/releases.atom" AERIAL_INSTALL_DIR="${T8}/apps" AERIAL_ROSETTA_PATH="${T8}/rosetta" bash "${INSTALLER}" --version latest 2>&1)"; then exit 1; fi
grep -q "no published desktop release found" <<< "${err}"; [[ ! -e "${T8}/calls.log" && ! -e "${T8}/apps/Aerial.app" ]]

# 9. Piped stdin succeeds; 10. Existing Aerial.app preserved when codesign fails.
T9="${TMP_ROOT}/t9"; setup_fixture "${T9}"; touch "${T9}/rosetta"
out="$(PATH="${T9}/bin:${PATH}" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T9}/apps" AERIAL_ROSETTA_PATH="${T9}/rosetta" AERIAL_SKIP_OPEN=1 bash < "${INSTALLER}")"
grep -q "^xattr -cr ${T9}/apps/Aerial.app$" "${T9}/calls.log"; grep -q "http://127.0.0.1:30090/setup" <<< "${out}"
T10="${TMP_ROOT}/t10"; setup_fixture "${T10}"; touch "${T10}/rosetta"; mkdir -p "${T10}/apps/Aerial.app"; echo "old" > "${T10}/apps/Aerial.app/marker"
printf '#!/usr/bin/env bash\nexit 1\n' > "${T10}/bin/codesign"; chmod +x "${T10}/bin/codesign"
if PATH="${T10}/bin:${PATH}" AERIAL_RELEASE_URL="https://example.test" AERIAL_INSTALL_DIR="${T10}/apps" AERIAL_ROSETTA_PATH="${T10}/rosetta" AERIAL_SKIP_OPEN=1 bash "${INSTALLER}" 2>/dev/null; then exit 1; fi
[[ "$(cat "${T10}/apps/Aerial.app/marker")" == "old" ]]

echo "PASS: install-macos_test.sh"
