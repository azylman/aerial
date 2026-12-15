#!/usr/bin/env bash
set -euo pipefail

render_startup_script() {
  python3 - "$1" "$2" "$3" "${4:-}" <<'PY'
import re, sys
tpl, out, proj, host = sys.argv[1:5]
v = {"project_id": proj, "image_registry": "ghcr.io/azylman", "enable_tailscale": "false", "tailscale_secret_id": "", "tailscale_accept_routes": "true", "cloudflare_secret_id": "", "cnpg_backup_secret_id": "", "setup_wizard_allowed_hosts": host}
rendered = re.sub(r"\$\$|\$\{([a-z_]+)\}", lambda m: "$" if m.group(0) == "$$" else v[m.group(1)], open(tpl, encoding="utf-8").read())
open(out, "w", encoding="utf-8").write(rendered)
PY
}

launch_aerial_gcp() {
  local script_dir template_path active_account project_id="" region="" zone="" zone_explicit="false" machine_type="e2-standard-2" name_prefix="aerial"
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --project) project_id="${2:?--project requires a value}"; shift 2 ;;
      --project=*) project_id="${1#*=}"; shift ;;
      --region) region="${2:?--region requires a value}"; shift 2 ;;
      --region=*) region="${1#*=}"; shift ;;
      --zone) zone="${2:?--zone requires a value}"; zone_explicit="true"; shift 2 ;;
      --zone=*) zone="${1#*=}"; zone_explicit="true"; shift ;;
      --machine-type) machine_type="${2:?--machine-type requires a value}"; shift 2 ;;
      --machine-type=*) machine_type="${1#*=}"; shift ;;
      --name-prefix) name_prefix="${2:?--name-prefix requires a value}"; shift 2 ;;
      --name-prefix=*) name_prefix="${1#*=}"; shift ;;
      -h|--help) echo "Usage: launch.sh [--project ID] [--region R] [--zone Z] [--machine-type T] [--name-prefix P]"; return 0 ;;
      *) echo "Unknown option: $1" >&2; return 1 ;;
    esac
  done
  if [[ -n "${zone}" ]]; then [[ -z "${region}" || "${zone%-*}" == "${region}" ]] || { echo "Zone '${zone}' does not match region '${region}'." >&2; return 1; }; region="${zone%-*}"; fi
  region="${region:-us-central1}"; zone="${zone:-${region}-a}"
  script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"; template_path="${script_dir}/../terraform/templates/startup.sh.tftpl"
  command -v gcloud >/dev/null 2>&1 || { echo "Missing required command: gcloud" >&2; return 1; }
  command -v python3 >/dev/null 2>&1 || { echo "Missing required command: python3" >&2; return 1; }
  active_account="$(gcloud auth list --filter=status:ACTIVE --format='value(account)' 2>/dev/null | head -n1 || true)"
  [[ -n "${active_account}" ]] || gcloud auth login
  [[ -n "${project_id}" ]] || project_id="$(gcloud config get-value project 2>/dev/null || true)"
  if [[ -z "${project_id}" || "${project_id}" == "(unset)" ]]; then gcloud projects list --format="table(projectId,name)"; read -rp "Enter target GCP Project ID: " project_id; fi
  [[ -n "${project_id}" && "${project_id}" != "(unset)" ]] || { echo "A valid GCP Project ID is required." >&2; return 1; }
  gcloud config set project "${project_id}" >/dev/null
  local vpc="${name_prefix}-vpc" subnet="${name_prefix}-subnet" fw="${name_prefix}-allow-iap" vm_name="${name_prefix}-node"
  local sa_email="${vm_name}@${project_id}.iam.gserviceaccount.com" preview_host="" rendered_startup="" ssh_ctl_dir="" ssh_ctl_path="" existing_zone=""
  [[ -z "${WEB_HOST:-}" ]] || preview_host="8080-${WEB_HOST}"
  cleanup_launch() {
    trap - EXIT RETURN
    [[ -z "${ssh_ctl_path:-}" ]] || ssh -O exit -S "${ssh_ctl_path}" _ >/dev/null 2>&1 || true
    [[ -z "${ssh_ctl_dir:-}" ]] || rm -rf "${ssh_ctl_dir}"; [[ -z "${rendered_startup:-}" ]] || rm -f "${rendered_startup}"
  }
  trap cleanup_launch EXIT RETURN
  existing_zone="$(gcloud compute instances list --project="${project_id}" --filter="name=${vm_name}" --format='value(zone.basename())' 2>/dev/null | head -n1 || true)"
  if [[ -n "${existing_zone}" ]]; then
    [[ "${zone_explicit}" != "true" || "${existing_zone}" == "${zone}" ]] || { echo "Existing VM '${vm_name}' found in zone '${existing_zone}', which differs from --zone '${zone}'." >&2; return 1; }
    zone="${existing_zone}"; echo "Existing VM '${vm_name}' found in ${zone}; skipping provisioning and reconnecting..."
  else
    echo "[1/5] Enabling GCP APIs (compute, iap, iam, workspace)..."
    gcloud services enable compute.googleapis.com iap.googleapis.com iam.googleapis.com gmail.googleapis.com calendar-json.googleapis.com tasks.googleapis.com --project="${project_id}" --quiet
    echo "[2/5] Ensuring VPC '${vpc}' and subnet '${subnet}'..."
    gcloud compute networks describe "${vpc}" --project="${project_id}" >/dev/null 2>&1 || gcloud compute networks create "${vpc}" --project="${project_id}" --subnet-mode=custom --quiet
    gcloud compute networks subnets describe "${subnet}" --region="${region}" --project="${project_id}" >/dev/null 2>&1 || gcloud compute networks subnets create "${subnet}" --project="${project_id}" --network="${vpc}" --region="${region}" --range="$(printf '%s.%s.%s.%s/24' 10 96 0 0)" --enable-private-ip-google-access --quiet
    echo "[3/5] Ensuring IAP firewall rule '${fw}'..."
    gcloud compute firewall-rules describe "${fw}" --project="${project_id}" >/dev/null 2>&1 || gcloud compute firewall-rules create "${fw}" --project="${project_id}" --network="${vpc}" --direction=INGRESS --action=ALLOW --rules=tcp:22,tcp:30090 --source-ranges=35.235.240.0/20 --target-tags="${vm_name}" --quiet
    echo "[4/5] Ensuring service account '${sa_email}'..."
    gcloud iam service-accounts describe "${sa_email}" --project="${project_id}" >/dev/null 2>&1 || gcloud iam service-accounts create "${vm_name}" --project="${project_id}" --display-name="Aerial k3s Node (${vm_name})" --quiet
    rendered_startup="$(mktemp)"; render_startup_script "${template_path}" "${rendered_startup}" "${project_id}" "${preview_host}"
    echo "[5/5] Creating shielded VM '${vm_name}' (${machine_type}) in ${zone}..."
    local attempt create_err="" create_rc=0
    for attempt in 1 2 3 4 5; do
      create_rc=0
      create_err="$(gcloud compute instances create "${vm_name}" --project="${project_id}" --zone="${zone}" --machine-type="${machine_type}" --subnet="${subnet}" --tags="${vm_name}" --image-project=aerial-public --image-family=aerial-k3s-ubuntu-2604-amd64 --boot-disk-size=50GB --boot-disk-type=pd-balanced --shielded-secure-boot --shielded-vtpm --shielded-integrity-monitoring --service-account="${sa_email}" --scopes=https://www.googleapis.com/auth/cloud-platform --metadata=enable-oslogin=TRUE --metadata-from-file="startup-script=${rendered_startup}" --quiet 2>&1)" || create_rc=$?
      [[ "${create_rc}" -eq 0 ]] && break
      if [[ "${attempt}" -lt 5 && "${create_err}" == *"service account"* ]]; then sleep 5; continue; fi
      echo "${create_err}" >&2; return "${create_rc}"
    done
  fi
  local oauth_consent_url="https://console.cloud.google.com/apis/credentials/consent?project=${project_id}" oauth_creds_url="https://console.cloud.google.com/apis/credentials?project=${project_id}"
  local probe_out="" probe_line="" svc_ip="" setup_url="" current_hosts="" setup_path preview_url
  ssh_ctl_dir="$(mktemp -d)"; ssh_ctl_path="${ssh_ctl_dir}/ctl"
  local -a ssh_base=(gcloud compute ssh "${vm_name}" --zone="${zone}" --project="${project_id}" --tunnel-through-iap --quiet --ssh-flag="-o ControlMaster=auto" --ssh-flag="-o ControlPath=${ssh_ctl_path}" --ssh-flag="-o ControlPersist=120")
  echo "Waiting for ${vm_name} Setup Wizard (/healthz) over IAP SSH..."
  for _ in $(seq 1 60); do
    probe_out="$("${ssh_base[@]}" --command="ip=\$(sudo k3s kubectl -n default get svc setup-wizard -o jsonpath='{.spec.clusterIP}' 2>/dev/null) && [ -n \"\${ip}\" ] && sudo test -s /var/lib/aerial/setup-wizard-url.txt && curl -fsS \"http://\${ip}:8090/healthz\" >/dev/null && hosts=\$(sudo k3s kubectl -n default get configmap setup-wizard-env -o jsonpath='{.data.ALLOWED_HOSTS}' 2>/dev/null || true) && printf '__AERIAL_PROBE__|%s|%s|%s\n' \"\${ip}\" \"\$(sudo cat /var/lib/aerial/setup-wizard-url.txt)\" \"\${hosts}\"" 2>/dev/null || true)"
    probe_line="$(grep -m1 '^__AERIAL_PROBE__|' <<<"${probe_out}" || true)"
    if [[ -n "${probe_line}" ]]; then IFS='|' read -r _ svc_ip setup_url current_hosts <<<"${probe_line}"; [[ -n "${svc_ip}" && -n "${setup_url}" ]] && break; fi
    sleep 5
  done
  [[ -n "${setup_url}" && -n "${svc_ip}" ]] || { echo "Timed out waiting for Setup Wizard on ${vm_name}." >&2; return 1; }
  setup_path="${setup_url#http://127.0.0.1:8080}"; preview_url="http://127.0.0.1:8080${setup_path}"
  if [[ -n "${preview_host}" ]]; then
    preview_url="https://${preview_host}${setup_path}"
    [[ "${current_hosts}" == "${preview_host}" ]] || "${ssh_base[@]}" --command="sudo k3s kubectl -n default create configmap setup-wizard-env --from-literal=ALLOWED_HOSTS=${preview_host} --dry-run=client -o yaml | sudo k3s kubectl apply -f - && sudo k3s kubectl -n default rollout restart deployment/setup-wizard && sudo k3s kubectl -n default rollout status deployment/setup-wizard --timeout=120s"
  fi
  cleanup_launch; trap - EXIT RETURN
  exec "${script_dir}/open-tunnel.sh" "${vm_name}" "${zone}" "${project_id}" "${svc_ip}" "${preview_url}" "${preview_host}" "${oauth_consent_url}" "${oauth_creds_url}"
}
if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then launch_aerial_gcp "$@"; fi
