#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LAUNCH_SH="${SCRIPT_DIR}/launch.sh"
TEARDOWN_SH="${SCRIPT_DIR}/teardown.sh"
TEMPLATE_PATH="${SCRIPT_DIR}/../terraform/templates/startup.sh.tftpl"
TMP_ROOT="$(mktemp -d)"; trap 'rm -rf "${TMP_ROOT}"' EXIT

assert_no_match() { if grep -qE "$1" "$2"; then echo "FAIL: unexpected match '$1' in $2" >&2; exit 1; fi; }

# 1. Verify render_startup_script produces valid bash with zero leftover Terraform tokens.
# shellcheck source=deploy/gcp/cloudshell/launch.sh
source "${LAUNCH_SH}"
RENDERED="${TMP_ROOT}/startup.sh"
render_startup_script "${TEMPLATE_PATH}" "${RENDERED}" "test-proj-123" "8080-cs.example.com"
bash -n "${RENDERED}"
assert_no_match '\$\$\{' "${RENDERED}"
for v in project_id image_registry enable_tailscale tailscale_secret_id tailscale_accept_routes cloudflare_secret_id cnpg_backup_secret_id setup_wizard_allowed_hosts; do
  assert_no_match "\\\$\{${v}\}" "${RENDERED}"
done
grep -qx 'PROJECT_ID="test-proj-123"' "${RENDERED}"
grep -qx 'SETUP_WIZARD_ALLOWED_HOSTS="8080-cs.example.com"' "${RENDERED}"
for expected in '20-swap.conf' 'failSwapOn: false' 'swapBehavior: LimitedSwap' 'aerial-zram-swap.service' '99-aerial-zram.conf'; do grep -Fq "${expected}" "${RENDERED}" || { echo "FAIL: missing '${expected}' in ${RENDERED}" >&2; exit 1; }; done

# 2. Hermetic sandbox with stubbed gcloud + open-tunnel.sh.
S1="${TMP_ROOT}/s1"
mkdir -p "${S1}/bin" "${S1}/deploy/gcp/cloudshell" "${S1}/deploy/gcp/terraform/templates" "${S1}/state"
cp "${LAUNCH_SH}" "${S1}/deploy/gcp/cloudshell/launch.sh"
cp "${TEARDOWN_SH}" "${S1}/deploy/gcp/cloudshell/teardown.sh"
cp "${TEMPLATE_PATH}" "${S1}/deploy/gcp/terraform/templates/startup.sh.tftpl"
chmod +x "${S1}/deploy/gcp/cloudshell/launch.sh" "${S1}/deploy/gcp/cloudshell/teardown.sh"
printf '#!/usr/bin/env bash\nprintf "%%s\\n" "$*" > "${TUNNEL_ARGS_FILE}"\n' > "${S1}/deploy/gcp/cloudshell/open-tunnel.sh"
printf '#!/usr/bin/env bash\nexit 0\n' > "${S1}/bin/ssh"
printf '#!/usr/bin/env bash\nexit 0\n' > "${S1}/bin/sleep"
cat > "${S1}/bin/gcloud" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >> "${GCLOUD_LOG}"
not_found() { echo "ERROR: resource was not found" >&2; exit 1; }
case "${1:-} ${2:-} ${3:-} ${4:-}" in
  "auth list "*) echo "tester@example.com" ;;
  "config get-value project "*) echo "test-proj-123" ;;
  "config set project "*|"services enable "*) ;;
  "compute instances list "*) [[ -f "${STATE_DIR}/vm" ]] && cat "${STATE_DIR}/vm" || true ;;
  "compute instances describe "*) [[ -f "${STATE_DIR}/vm" ]] || not_found ;;
  "compute instances create "*) z="$(printf '%s\n' "$@" | sed -n 's/^--zone=//p')"; echo "${z:-us-central1-a}" > "${STATE_DIR}/vm" ;;
  "compute instances delete "*) [[ -z "${FAIL_DELETE:-}" ]] || { echo "ERROR: permission denied" >&2; exit 1; }; rm -f "${STATE_DIR}/vm" ;;
  "compute networks describe "*) [[ -f "${STATE_DIR}/vpc" ]] || not_found ;;
  "compute networks create "*) touch "${STATE_DIR}/vpc" ;;
  "compute networks delete "*) rm -f "${STATE_DIR}/vpc" ;;
  "compute networks subnets describe"*) [[ -f "${STATE_DIR}/subnet" ]] || not_found ;;
  "compute networks subnets create"*) touch "${STATE_DIR}/subnet" ;;
  "compute networks subnets delete"*) rm -f "${STATE_DIR}/subnet" ;;
  "compute firewall-rules describe "*) [[ -f "${STATE_DIR}/fw" ]] || not_found ;;
  "compute firewall-rules create "*) touch "${STATE_DIR}/fw" ;;
  "compute firewall-rules delete "*) rm -f "${STATE_DIR}/fw" ;;
  "iam service-accounts list "*) [[ -f "${STATE_DIR}/sa" ]] && echo "aerial-node@test-proj-123.iam.gserviceaccount.com" || true ;;
  "iam service-accounts describe "*) [[ -f "${STATE_DIR}/sa" ]] || { echo "ERROR: PERMISSION_DENIED: denied on resource (or it may not exist)." >&2; exit 1; } ;;
  "iam service-accounts create "*) touch "${STATE_DIR}/sa" ;;
  "iam service-accounts delete "*) rm -f "${STATE_DIR}/sa" ;;
  "compute ssh "*)
    if [[ ! -f "${STATE_DIR}/ssh_keygen_done" ]]; then touch "${STATE_DIR}/ssh_keygen_done"; printf 'Generating public/private rsa key pair.\n+---[RSA 3072]----+\n|   .o=+*         |\n+----[SHA256]-----+\n'; exit 1; fi
    echo "__AERIAL_PROBE__|198.51.100.10|http://127.0.0.1:8080/setup|8080-cs.example.com" ;;
  *) echo "unexpected gcloud call: $*" >&2; exit 99 ;;
esac
EOF
chmod +x "${S1}/deploy/gcp/cloudshell/open-tunnel.sh" "${S1}/bin/ssh" "${S1}/bin/sleep" "${S1}/bin/gcloud"

run_in_sandbox() {
  PATH="${S1}/bin:${PATH}" STATE_DIR="${S1}/state" GCLOUD_LOG="${S1}/gcloud.log" TUNNEL_ARGS_FILE="${S1}/tunnel.args" WEB_HOST="cs.example.com" "$@" </dev/null
}

# 2a. Fresh launch.sh with --zone derives region and creates all 5 resources in order.
run_in_sandbox "${S1}/deploy/gcp/cloudshell/launch.sh" --zone europe-west1-b
CREATE_SEQ="$(grep -E '^(services enable|compute networks create|compute networks subnets create|compute firewall-rules create|iam service-accounts create|compute instances create) ' "${S1}/gcloud.log" | awk '{if ($2=="networks" && $3=="subnets") print $1" "$2" "$3" "$4; else if ($1=="services") print $1" "$2; else print $1" "$2" "$3}')"
[[ "${CREATE_SEQ}" == $'services enable\ncompute networks create\ncompute networks subnets create\ncompute firewall-rules create\niam service-accounts create\ncompute instances create' ]]
grep -q -- '--region=europe-west1' "${S1}/gcloud.log"
[[ "$(cat "${S1}/tunnel.args")" == *"aerial-node europe-west1-b test-proj-123 198.51.100.10 https://8080-cs.example.com/setup 8080-cs.example.com"* ]]

# 2b. Re-running with no flags discovers VM across zones and reconnects without creating; mismatch fails cleanly without unbound variable.
if err_out="$(run_in_sandbox "${S1}/deploy/gcp/cloudshell/launch.sh" --zone us-east1-b 2>&1)"; then echo "FAIL: launch.sh should fail on --zone mismatch" >&2; exit 1; fi
[[ "${err_out}" == *"differs from --zone"* && "${err_out}" != *"unbound variable"* ]]
: > "${S1}/gcloud.log"; : > "${S1}/tunnel.args"
run_in_sandbox "${S1}/deploy/gcp/cloudshell/launch.sh"
assert_no_match '^(services enable|compute .* create|iam .* create) ' "${S1}/gcloud.log"
[[ "$(cat "${S1}/tunnel.args")" == *"aerial-node europe-west1-b "* ]]

# 2c. Failed delete surfaces non-zero; normal teardown deletes in reverse order and is idempotent.
if FAIL_DELETE=1 run_in_sandbox "${S1}/deploy/gcp/cloudshell/teardown.sh" --yes 2>/dev/null; then echo "FAIL: teardown should fail when delete fails" >&2; exit 1; fi
: > "${S1}/gcloud.log"
run_in_sandbox "${S1}/deploy/gcp/cloudshell/teardown.sh" --yes
DELETE_SEQ="$(grep -E '^(compute instances delete|compute firewall-rules delete|compute networks subnets delete|compute networks delete|iam service-accounts delete) ' "${S1}/gcloud.log" | awk '{if ($2=="networks" && $3=="subnets") print $1" "$2" "$3" "$4; else print $1" "$2" "$3}')"
[[ "${DELETE_SEQ}" == $'compute instances delete\ncompute firewall-rules delete\ncompute networks subnets delete\ncompute networks delete\niam service-accounts delete' ]]
: > "${S1}/gcloud.log"
run_in_sandbox "${S1}/deploy/gcp/cloudshell/teardown.sh" --yes
assert_no_match ' delete ' "${S1}/gcloud.log"

echo "PASS: launch_test.sh"
