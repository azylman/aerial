#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALLER="${SCRIPT_DIR}/install.sh"
TMP_ROOT="$(mktemp -d)"
trap 'rm -rf "${TMP_ROOT}"' EXIT

setup_fixture() {
  local dir="$1"
  mkdir -p "${dir}/bin"
  printf '#!/usr/bin/env bash\nif [[ "${1:-}" == "-s" ]]; then echo "${MOCK_OS:-Linux}"; else echo "x86_64"; fi\n' > "${dir}/bin/uname"
  cat > "${dir}/bin/curl" <<EOF
#!/usr/bin/env bash
url=""
printf '%s\n' "\$*" >> "${dir}/curl_args.log"
while [[ \$# -gt 0 ]]; do
  case "\$1" in
    --proto|-H|-o) shift 2 ;;
    -*) shift ;;
    *) url="\$1"; shift ;;
  esac
done
printf '%s\n' "\${url}" >> "${dir}/curl_urls.log"
if [[ "\${MOCK_CURL_FAIL:-0}" == "1" ]]; then
  printf 'echo "should not execute" >> "%s/executed.log"\n' "${dir}"
  exit 22
fi
name="\$(basename "\${url}")"
printf 'printf "script=%%s args=[%%s]\\n" "%s" "\$*" >> "%s/executed.log"\n' "\${name}" "${dir}"
EOF
  chmod +x "${dir}/bin/uname" "${dir}/bin/curl"
}

# 1. Darwin dispatches to install-macos.sh using default base URL with HTTPS enforcement.
T1="${TMP_ROOT}/t1"
setup_fixture "${T1}"
PATH="${T1}/bin:${PATH}" MOCK_OS="Darwin" bash "${INSTALLER}"
grep -Fqx "https://aerial.zylman.com/install-macos.sh" "${T1}/curl_urls.log"
grep -Fq -- "--proto =https --tlsv1.2" "${T1}/curl_args.log"
grep -Fqx "script=install-macos.sh args=[]" "${T1}/executed.log"

# 2. Linux dispatches to install-linux.sh using default base URL and forwards --version.
T2="${TMP_ROOT}/t2"
setup_fixture "${T2}"
PATH="${T2}/bin:${PATH}" MOCK_OS="Linux" bash "${INSTALLER}" --version desktop/v1.2.3
grep -Fqx "https://aerial.zylman.com/install-linux.sh" "${T2}/curl_urls.log"
grep -Fqx "script=install-linux.sh args=[--version desktop/v1.2.3]" "${T2}/executed.log"

# 3. Darwin forwards arguments and honors AERIAL_INSTALL_BASE_URL (with trailing slash stripped).
T3="${TMP_ROOT}/t3"
setup_fixture "${T3}"
PATH="${T3}/bin:${PATH}" MOCK_OS="Darwin" AERIAL_INSTALL_BASE_URL="http://127.0.0.1:8080/" \
  bash "${INSTALLER}" --version desktop/v9.9.9
grep -Fqx "http://127.0.0.1:8080/install-macos.sh" "${T3}/curl_urls.log"
if grep -Fq -- "--proto" "${T3}/curl_args.log"; then
  echo "FAIL: non-HTTPS base URL should not pass --proto =https" >&2
  exit 1
fi
grep -Fqx "script=install-macos.sh args=[--version desktop/v9.9.9]" "${T3}/executed.log"

# 4. Piped stdin (curl ... | bash) works when BASH_SOURCE is unset.
T4="${TMP_ROOT}/t4"
setup_fixture "${T4}"
PATH="${T4}/bin:${PATH}" MOCK_OS="Linux" bash < "${INSTALLER}"
grep -Fqx "https://aerial.zylman.com/install-linux.sh" "${T4}/curl_urls.log"
grep -Fqx "script=install-linux.sh args=[]" "${T4}/executed.log"

# 5. Unsupported OS (Windows Git Bash / FreeBSD) prints clear error with PowerShell hint and exits 1.
for bad_os in "MINGW64_NT-10.0" "FreeBSD"; do
  T5="${TMP_ROOT}/t5_${bad_os}"
  setup_fixture "${T5}"
  if err="$(PATH="${T5}/bin:${PATH}" MOCK_OS="${bad_os}" bash "${INSTALLER}" 2>&1)"; then
    echo "FAIL: expected non-zero exit for ${bad_os}" >&2
    exit 1
  fi
  grep -Fq "Unsupported OS: ${bad_os}" <<< "${err}"
  grep -Fq "irm https://aerial.zylman.com/install.ps1 | iex" <<< "${err}"
  if [[ -e "${T5}/curl_urls.log" || -e "${T5}/executed.log" ]]; then
    echo "FAIL: curl or installer executed for unsupported OS ${bad_os}" >&2
    exit 1
  fi
done

# 6. Failing curl exits non-zero without executing partial output.
T6="${TMP_ROOT}/t6"
setup_fixture "${T6}"
if PATH="${T6}/bin:${PATH}" MOCK_OS="Linux" MOCK_CURL_FAIL="1" bash "${INSTALLER}" 2>/dev/null; then
  echo "FAIL: expected non-zero exit when curl fails" >&2
  exit 1
fi
if [[ -e "${T6}/executed.log" ]]; then
  echo "FAIL: remote script executed despite curl failure" >&2
  exit 1
fi

echo "PASS: install_test.sh"
