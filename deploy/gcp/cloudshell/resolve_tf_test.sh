#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RESOLVE_TF="${SCRIPT_DIR}/resolve-tf.sh"
TMP_ROOT="$(mktemp -d)"; trap 'rm -rf "${TMP_ROOT}"' EXIT

SYS_BIN="${TMP_ROOT}/sysbin"; mkdir -p "${SYS_BIN}"
for tool in bash cat head mktemp tar gzip cp mkdir install rm dirname sha256sum; do
  ln -s "$(command -v "${tool}")" "${SYS_BIN}/${tool}"
done

setup_base() {
  local dir="$1"
  mkdir -p "${dir}/bin" "${dir}/home"
  printf '#!/usr/bin/env bash\nif [[ "${1:-}" == "-s" ]]; then echo "${MOCK_OS:-Linux}"; else echo "${MOCK_ARCH:-x86_64}"; fi\n' > "${dir}/bin/uname"
  printf '#!/usr/bin/env bash\necho "unexpected curl invocation" >&2; exit 99\n' > "${dir}/bin/curl"
  chmod +x "${dir}/bin/uname" "${dir}/bin/curl"
}

make_tofu_tarball() {
  local out_tar="$1" stage
  stage="$(mktemp -d)"
  printf '#!/usr/bin/env bash\necho "OpenTofu v1.13.11"\n' > "${stage}/tofu"
  chmod +x "${stage}/tofu"
  tar -czf "${out_tar}" -C "${stage}" tofu
  rm -rf "${stage}"
}

stub_curl_tarball() {
  local dir="$1" tarball="$2"
  cat > "${dir}/bin/curl" <<EOF
#!/usr/bin/env bash
out=""; while [[ \$# -gt 0 ]]; do case "\$1" in -o) out="\$2"; shift 2 ;; *) shift ;; esac; done
cp "${tarball}" "\${out}"
EOF
  chmod +x "${dir}/bin/curl"
}

run_resolve() {
  local dir="$1"; shift || true
  env -i HOME="${dir}/home" PATH="${dir}/bin:${SYS_BIN}" "$@" bash "${RESOLVE_TF}"
}

# (1) Terraform 1.5.7 on PATH is selected.
T1="${TMP_ROOT}/t1"; setup_base "${T1}"
printf '#!/usr/bin/env bash\necho "Terraform v1.5.7"\n' > "${T1}/bin/terraform"; chmod +x "${T1}/bin/terraform"
[[ "$(run_resolve "${T1}")" == "${T1}/bin/terraform" ]]

# (2) Terraform < 1.5 is skipped and falls back to tofu on PATH.
T2="${TMP_ROOT}/t2"; setup_base "${T2}"
printf '#!/usr/bin/env bash\necho "Terraform v1.4.9"\n' > "${T2}/bin/terraform"
printf '#!/usr/bin/env bash\necho "OpenTofu v1.13.11"\n' > "${T2}/bin/tofu"
chmod +x "${T2}/bin/terraform" "${T2}/bin/tofu"
[[ "$(run_resolve "${T2}")" == "${T2}/bin/tofu" ]]

# (3) Cached ~/.local/bin/tofu is reused without invoking curl.
T3="${TMP_ROOT}/t3"; setup_base "${T3}"; mkdir -p "${T3}/home/.local/bin"
printf '#!/usr/bin/env bash\necho "OpenTofu v1.13.11"\n' > "${T3}/home/.local/bin/tofu"; chmod +x "${T3}/home/.local/bin/tofu"
[[ "$(run_resolve "${T3}")" == "${T3}/home/.local/bin/tofu" ]]

# (4) Checksum mismatch on a valid tarball containing tofu fails non-zero and installs nothing.
T4="${TMP_ROOT}/t4"; setup_base "${T4}"
make_tofu_tarball "${T4}/tampered.tar.gz"; stub_curl_tarball "${T4}" "${T4}/tampered.tar.gz"
if out="$(run_resolve "${T4}" 2>&1)"; then echo "expected mismatch failure, got: ${out}" >&2; exit 1; fi
[[ ! -e "${T4}/home/.local/bin/tofu" ]]

# (5) Verified download installs ~/.local/bin/tofu and returns its path.
T5="${TMP_ROOT}/t5"; setup_base "${T5}"
make_tofu_tarball "${T5}/valid.tar.gz"; stub_curl_tarball "${T5}" "${T5}/valid.tar.gz"
printf '#!/usr/bin/env bash\nline="$(cat)"\n[[ "${line}" == "a1a6709a90d0e83a8ad8108df9a1aeec7e9d33127670e5a4ccbe244125a79e44  "*"/tofu.tar.gz" ]]\n' > "${T5}/bin/sha256sum"
chmod +x "${T5}/bin/sha256sum"
[[ "$(run_resolve "${T5}")" == "${T5}/home/.local/bin/tofu" && -x "${T5}/home/.local/bin/tofu" ]]

echo "PASS: resolve_tf_test.sh"
