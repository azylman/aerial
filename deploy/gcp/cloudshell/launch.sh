#!/usr/bin/env bash
set -euo pipefail

launch_aerial_gcp() {
  local script_dir tf_dir tf_bin active_account project_id choice region zone state_bucket
  local run_apply="true" enable_tailscale="false" tailscale_auth_key="" cloudflare_tunnel_token=""
  script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  tf_dir="$(cd "${script_dir}/../terraform" && pwd)"

  command -v gcloud >/dev/null 2>&1 || { echo "Missing required command: gcloud" >&2; return 1; }
  tf_bin="$("${script_dir}/resolve-tf.sh")"
  active_account="$(gcloud auth list --filter=status:ACTIVE --format='value(account)' 2>/dev/null | head -n1 || true)"
  [[ -n "${active_account}" ]] || gcloud auth login

  project_id="$(gcloud config get-value project 2>/dev/null || true)"
  if [[ -z "${project_id}" || "${project_id}" == "(unset)" ]]; then
    gcloud projects list --format="table(projectId,name)"
    read -rp "Enter target GCP Project ID: " project_id
  else
    read -rp "Use active GCP Project '${project_id}'? [Y/n] (or enter Project ID): " choice
    if [[ -n "${choice}" && ! "${choice}" =~ ^[Yy]$ ]]; then
      [[ "${choice}" =~ ^[Nn]$ ]] && { gcloud projects list --format="table(projectId,name)"; read -rp "Enter target GCP Project ID: " project_id; } || project_id="${choice}"
    fi
  fi
  [[ -n "${project_id}" && "${project_id}" != "(unset)" ]] || { echo "A valid GCP Project ID is required." >&2; return 1; }
  gcloud config set project "${project_id}" >/dev/null

  read -rp "GCP region for state/deployment [us-central1]: " region; region="${region:-us-central1}"
  state_bucket="${project_id}-aerial-tfstate"
  if ! gcloud storage buckets describe "gs://${state_bucket}" --project="${project_id}" >/dev/null 2>&1; then
    gcloud storage buckets create "gs://${state_bucket}" --project="${project_id}" --location="${region}" --uniform-bucket-level-access --public-access-prevention
  fi
  gcloud storage buckets update "gs://${state_bucket}" --versioning --public-access-prevention >/dev/null

  printf 'terraform {\n  backend "gcs" {}\n}\n' > "${tf_dir}/backend_override.tf"
  "${tf_bin}" -chdir="${tf_dir}" init -reconfigure -backend-config="bucket=${state_bucket}" -backend-config="prefix=aerial/terraform.tfstate"
  local state_list preview_host=""
  state_list="$("${tf_bin}" -chdir="${tf_dir}" state list)"
  if grep -qx 'google_compute_instance.aerial_vm' <<<"${state_list}"; then
    existing_vm="$("${tf_bin}" -chdir="${tf_dir}" output -raw vm_name 2>/dev/null || echo "aerial-node")"
    read -rp "Existing VM '${existing_vm}' found. Reconnect tunnel without modifying VM? [Y/n]: " choice
    if [[ -z "${choice}" || "${choice}" =~ ^[Yy]$ ]]; then
      run_apply="false"
    else
      echo "WARNING: Changing region, zone, or Tailscale/Cloudflare inputs replaces the VM and wipes its boot disk."
    fi
  fi
  [[ -z "${WEB_HOST:-}" ]] || preview_host="8080-${WEB_HOST}"
  if [[ "${run_apply}" == "true" ]]; then
    read -rp "GCP zone [${region}-a]: " zone; zone="${zone:-${region}-a}"
    echo "Optional Tailscale: private Day-2 dashboards (/setup, Console, Grafana) + --accept-routes for Home LAN access."
    read -rsp "Tailscale auth key (empty to skip): " tailscale_auth_key; echo ""
    [[ -z "${tailscale_auth_key}" ]] || enable_tailscale="true"
    read -rsp "Optional Cloudflare Tunnel token (empty to skip): " cloudflare_tunnel_token; echo ""
    export TF_VAR_tailscale_auth_key="${tailscale_auth_key}" TF_VAR_cloudflare_tunnel_token="${cloudflare_tunnel_token}"
    local tf_vars=(-var="project_id=${project_id}" -var="region=${region}" -var="zone=${zone}" -var="enable_tailscale=${enable_tailscale}")
    [[ -z "${preview_host}" ]] || tf_vars+=(-var="setup_wizard_allowed_hosts=${preview_host}")
    "${tf_bin}" -chdir="${tf_dir}" apply "${tf_vars[@]}"
    unset TF_VAR_tailscale_auth_key TF_VAR_cloudflare_tunnel_token tailscale_auth_key cloudflare_tunnel_token
  fi

  local vm_name vm_zone oauth_consent_url oauth_creds_url probe_out="" svc_ip="" setup_url="" current_hosts="" setup_path preview_url ssh_ctl_dir ssh_ctl_path
  vm_name="$("${tf_bin}" -chdir="${tf_dir}" output -raw vm_name)"
  vm_zone="$("${tf_bin}" -chdir="${tf_dir}" output -raw vm_zone)"
  oauth_consent_url="$("${tf_bin}" -chdir="${tf_dir}" output -raw google_oauth_consent_url)"
  oauth_creds_url="$("${tf_bin}" -chdir="${tf_dir}" output -raw google_oauth_credentials_url)"

  ssh_ctl_dir="$(mktemp -d)"; ssh_ctl_path="${ssh_ctl_dir}/ctl"
  # shellcheck disable=SC2064
  trap "ssh -O exit -S '${ssh_ctl_path}' _ >/dev/null 2>&1 || true; rm -rf '${ssh_ctl_dir}'" EXIT RETURN
  local -a ssh_base=(gcloud compute ssh "${vm_name}" --zone="${vm_zone}" --project="${project_id}" --tunnel-through-iap --quiet --ssh-flag="-o ControlMaster=auto" --ssh-flag="-o ControlPath=${ssh_ctl_path}" --ssh-flag="-o ControlPersist=120")

  echo "Waiting for ${vm_name} Setup Wizard (/healthz) over IAP SSH..."
  for _ in $(seq 1 60); do
    probe_out="$("${ssh_base[@]}" \
      --command="ip=\$(sudo k3s kubectl -n default get svc setup-wizard -o jsonpath='{.spec.clusterIP}' 2>/dev/null) && [ -n \"\${ip}\" ] && sudo test -s /var/lib/aerial/setup-wizard-url.txt && curl -fsS \"http://\${ip}:8090/healthz\" >/dev/null && hosts=\$(sudo k3s kubectl -n default get configmap setup-wizard-env -o jsonpath='{.data.ALLOWED_HOSTS}' 2>/dev/null || true) && printf '%s|%s|%s\n' \"\${ip}\" \"\$(sudo cat /var/lib/aerial/setup-wizard-url.txt)\" \"\${hosts}\"" 2>/dev/null || true)"
    if [[ "${probe_out}" == *"|"*"|"* ]]; then IFS='|' read -r svc_ip setup_url current_hosts <<<"${probe_out}"; break; fi
    sleep 5
  done
  [[ -n "${setup_url}" && -n "${svc_ip}" ]] || { echo "Timed out waiting for Setup Wizard on ${vm_name}." >&2; return 1; }

  setup_path="${setup_url#http://127.0.0.1:8080}"; preview_url="http://127.0.0.1:8080${setup_path}"
  if [[ -n "${preview_host}" ]]; then
    preview_url="https://${preview_host}${setup_path}"
    if [[ "${current_hosts}" != "${preview_host}" ]]; then
      "${ssh_base[@]}" --command="sudo k3s kubectl -n default create configmap setup-wizard-env --from-literal=ALLOWED_HOSTS=${preview_host} --dry-run=client -o yaml | sudo k3s kubectl apply -f - && sudo k3s kubectl -n default rollout restart deployment/setup-wizard && sudo k3s kubectl -n default rollout status deployment/setup-wizard --timeout=120s"
    fi
  fi
  ssh -O exit -S "${ssh_ctl_path}" _ >/dev/null 2>&1 || true; rm -rf "${ssh_ctl_dir}"; trap - EXIT RETURN
  echo "Cloud Shell Web Preview (port 8080): ${preview_url}"
  echo "Google OAuth Consent:     ${oauth_consent_url}"
  echo "Google OAuth Credentials: ${oauth_creds_url}"
  echo "Opening IAP tunnel to setup-wizard (${svc_ip}:8090) on localhost:8080 (Ctrl+C to close)..."
  exec gcloud compute ssh "${vm_name}" --zone="${vm_zone}" --project="${project_id}" --tunnel-through-iap -- -N -L "8080:${svc_ip}:8090"
}

launch_aerial_gcp "$@"
