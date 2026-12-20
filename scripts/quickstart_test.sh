#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
QUICKSTART="${SCRIPT_DIR}/quickstart.sh"
TMP_ROOT="$(mktemp -d)"; trap 'rm -rf "${TMP_ROOT}"' EXIT
TEST_GW="$(printf '%d.%d.%d.%d' 10 0 0 1)"
TEST_IP="$(printf '%d.%d.%d.%d' 10 0 0 42)"

setup_fixture() {
  local dir="$1"
  mkdir -p "${dir}/bin" "${dir}/sysctl.d" "${dir}/k3s-agent" "${dir}/data" "${dir}/kube" "${dir}/disk"
  printf 'MemTotal:       8388608 kB\n' > "${dir}/meminfo"
  printf '#!/usr/bin/env bash\nif [[ "${1:-}" == "-s" ]]; then echo "${MOCK_OS:-Linux}"; else echo "${MOCK_ARCH:-x86_64}"; fi\n' > "${dir}/bin/uname"
  printf '#!/usr/bin/env bash\nif [[ "${1:-}" == "-un" ]]; then echo "ubuntu"; else echo "0"; fi\n' > "${dir}/bin/id"
  printf '#!/usr/bin/env bash\nprintf "Filesystem 1024-blocks Used Available Capacity Mounted on\\n/dev/sda1 50000000 10000000 %%s 20%%%% /var/lib\\n" "${MOCK_DISK_KB:-31457280}"\n' > "${dir}/bin/df"
  printf '#!/usr/bin/env bash\nargs=(); while [[ $# -gt 0 ]]; do case "$1" in -o|-g) shift 2;; *) args+=("$1"); shift;; esac; done; exec "%s" "${args[@]}"\n' "$(command -v install)" > "${dir}/bin/install"
  printf '#!/usr/bin/env bash\necho "sysctl $*" >> "%s/calls.log"\n' "${dir}" > "${dir}/bin/sysctl"
  printf '#!/usr/bin/env bash\necho "kubectl $*" >> "%s/calls.log"\n[[ "$*" == *"get kustomization aerial-infra"* && "${MOCK_PREBOOT_PRESENT:-0}" != "1" ]] && exit 1; exit 0\n' "${dir}" > "${dir}/bin/kubectl"
  printf '#!/usr/bin/env bash\necho "1.1.1.1 via %s dev eth0 src %s uid 0"\n' "${TEST_GW}" "${TEST_IP}" > "${dir}/bin/ip"
  cat > "${dir}/bin/curl" <<EOF
#!/usr/bin/env bash
url=""; for a in "\$@"; do case "\$a" in http://*|https://*) url="\$a" ;; esac; done
echo "curl \${url}" >> "${dir}/calls.log"
if [[ "\${url}" == *"get.k3s.io"* ]]; then
  cat <<'K3SINST'
echo "k3s-install \$*" >> "${dir}/calls.log"
printf '#!/usr/bin/env bash\necho "k3s version %s (abc123)"\n' "\${MOCK_K3S_VER:-v1.35.2+k3s1}" > "${dir}/bin/k3s"
chmod +x "${dir}/bin/k3s"
K3SINST
elif [[ "\${url}" == *"fluxcd.io/install.sh"* ]]; then
  cat <<'FLUXINST'
echo "flux-install" >> "${dir}/calls.log"
printf '#!/usr/bin/env bash\necho "flux \$*" >> "${dir}/calls.log"\n' > "${dir}/bin/flux"
chmod +x "${dir}/bin/flux"
FLUXINST
fi
EOF
  chmod +x "${dir}/bin/"*
}

run_qs() {
  local dir="$1"; shift
  PATH="${dir}/bin:/usr/bin:/bin" USER="ubuntu" KUBECONFIG="${dir}/kube/config" \
    AERIAL_SYSCTL_DIR="${dir}/sysctl.d" AERIAL_K3S_AGENT_DIR="${dir}/k3s-agent" \
    AERIAL_DATA_DIR="${dir}/data" AERIAL_MEMINFO_PATH="${dir}/meminfo" \
    AERIAL_DISK_CHECK_PATH="${dir}/disk" AERIAL_BOOTSTRAP_MANIFESTS="https://example.test/setup-wizard.yaml" AERIAL_PREBOOT_FLUX_MANIFEST="https://example.test/preboot-flux.yaml" "$@"
}

# (a) Happy path fresh install writes sysctl + containerd + kubelet configs, installs flux, applies bootstrap manifest, prints LAN URL and ssh -L hint.
T1="${TMP_ROOT}/t1"; setup_fixture "${T1}"
out="$(run_qs "${T1}" bash "${QUICKSTART}" 2>&1)"
grep -Fqx "kernel.apparmor_restrict_unprivileged_unconfined = 0" "${T1}/sysctl.d/99-apparmor-unconfined.conf"
grep -Fqx "fs.inotify.max_user_instances = 8192" "${T1}/sysctl.d/99-aerial-inotify.conf"
grep -Fqx "fs.inotify.max_user_watches = 524288" "${T1}/sysctl.d/99-aerial-inotify.conf"
grep -Fq "discard_unpacked_layers = true" "${T1}/k3s-agent/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml"
grep -Fq "maxParallelImagePulls: 5" "${T1}/k3s-agent/etc/kubelet.conf.d/10-parallel-pulls.conf"
grep -Fq "sysctl -p ${T1}/sysctl.d/99-apparmor-unconfined.conf" "${T1}/calls.log"
grep -Fq "sysctl -p ${T1}/sysctl.d/99-aerial-inotify.conf" "${T1}/calls.log"
grep -Fq "k3s-install --disable traefik --disable servicelb --disable helm-controller" "${T1}/calls.log"
grep -Fq "flux-install" "${T1}/calls.log"; grep -Fq "flux install" "${T1}/calls.log"
grep -Fq "kubectl apply -f https://example.test/setup-wizard.yaml" "${T1}/calls.log"
grep -Fq "kubectl wait --for=condition=Established crd/gitrepositories.source.toolkit.fluxcd.io crd/kustomizations.kustomize.toolkit.fluxcd.io --timeout=120s" "${T1}/calls.log"
grep -Fq "kubectl apply --server-side -f https://example.test/preboot-flux.yaml" "${T1}/calls.log"
if grep -Fq "WARN:" <<< "${out}"; then exit 1; fi
grep -Fq "http://${TEST_IP}:30090/" <<< "${out}"; grep -Fq "ssh -L 30090:127.0.0.1:30090 ubuntu@<host>" <<< "${out}"
[[ -d "${T1}/data/brain-data" && -d "${T1}/data/ci-cache" && -d "${T1}/data/codex-auth" ]]
# (b) Existing k3s >= 1.35 skips k3s install and existing aerial-infra skips preboot apply.
T2="${TMP_ROOT}/t2"; setup_fixture "${T2}"
printf '#!/usr/bin/env bash\necho "k3s version v1.35.4+k3s1 (def456)"\n' > "${T2}/bin/k3s"; chmod +x "${T2}/bin/k3s"
out="$(MOCK_PREBOOT_PRESENT=1 run_qs "${T2}" bash "${QUICKSTART}" 2>&1)"
if grep -Fq "k3s-install" "${T2}/calls.log" || grep -Fq "preboot-flux.yaml" "${T2}/calls.log"; then exit 1; fi
grep -Fq "flux install" "${T2}/calls.log"; grep -Fq "restart k3s" <<< "${out}"; grep -Fq "http://${TEST_IP}:30090/" <<< "${out}"
# (c) Existing k3s < 1.35 fails cleanly without side effects.
T3="${TMP_ROOT}/t3"; setup_fixture "${T3}"
printf '#!/usr/bin/env bash\necho "k3s version v1.34.9+k3s1 (old123)"\n' > "${T3}/bin/k3s"; chmod +x "${T3}/bin/k3s"
if err="$(run_qs "${T3}" bash "${QUICKSTART}" 2>&1)"; then exit 1; fi
grep -Fq "ImageVolume requires k3s >= 1.35" <<< "${err}"; grep -Fq -- "--disable traefik --disable servicelb --disable helm-controller" <<< "${err}"
[[ ! -e "${T3}/calls.log" && ! -e "${T3}/sysctl.d/99-apparmor-unconfined.conf" && ! -e "${T3}/k3s-agent/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml" ]]
# (d) Unsupported arch rejected without side effects.
T4="${TMP_ROOT}/t4"; setup_fixture "${T4}"
if err="$(MOCK_ARCH="armv7l" run_qs "${T4}" bash "${QUICKSTART}" 2>&1)"; then exit 1; fi
grep -Fq "Unsupported architecture: armv7l" <<< "${err}"; [[ ! -e "${T4}/calls.log" && ! -e "${T4}/sysctl.d/99-apparmor-unconfined.conf" ]]
# (e) Piped stdin (bash < scripts/quickstart.sh) succeeds.
T5="${TMP_ROOT}/t5"; setup_fixture "${T5}"
out="$(run_qs "${T5}" bash < "${QUICKSTART}")"
grep -Fq "k3s-install --disable traefik --disable servicelb --disable helm-controller" "${T5}/calls.log"
grep -Fq "http://${TEST_IP}:30090/" <<< "${out}"; grep -Fq "ssh -L 30090:127.0.0.1:30090 ubuntu@<host>" <<< "${out}"
# (f) Failed config write exits non-zero; (g) <8 GiB RAM / <30 GiB disk warn; no --web flag.
T6="${TMP_ROOT}/t6"; setup_fixture "${T6}"; mkdir -p "${T6}/sysctl.d/99-apparmor-unconfined.conf"
if out="$(run_qs "${T6}" bash "${QUICKSTART}" 2>&1)"; then exit 1; fi; if grep -Fq "Setup Wizard is ready" <<< "${out}"; then exit 1; fi
T7="${TMP_ROOT}/t7"; setup_fixture "${T7}"; printf 'MemTotal:       4194304 kB\n' > "${T7}/meminfo"
out="$(MOCK_DISK_KB=15728640 run_qs "${T7}" bash "${QUICKSTART}" 2>&1)"
grep -Fq "Detected <8 GiB RAM" <<< "${out}"; grep -Fq "Detected <30 GiB free" <<< "${out}"
if grep -Fq -- "--web" "${QUICKSTART}"; then exit 1; fi
echo "PASS: quickstart_test.sh"
