#!/usr/bin/env bash
set -euo pipefail

launch_aerial_gcp() {
  local script_dir tf_dir active_account project_id choice region zone
  local enable_tailscale="false" tailscale_auth_key="" cloudflare_tunnel_token=""
  script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  tf_dir="$(cd "${script_dir}/../terraform" && pwd)"

  for cmd in gcloud terraform; do
    command -v "${cmd}" >/dev/null 2>&1 || { echo "Missing required command: ${cmd}" >&2; return 1; }
  done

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

  read -rp "GCP region [us-central1]: " region; region="${region:-us-central1}"
  read -rp "GCP zone [${region}-a]: " zone; zone="${zone:-${region}-a}"

  echo "Optional Tailscale: private Day-2 dashboards (/setup, Console, Grafana) + --accept-routes for Home LAN access."
  read -rsp "Tailscale auth key (empty to skip): " tailscale_auth_key; echo ""
  [[ -z "${tailscale_auth_key}" ]] || enable_tailscale="true"
  read -rsp "Optional Cloudflare Tunnel token (empty to skip): " cloudflare_tunnel_token; echo ""

  local state_bucket="${project_id}-aerial-tfstate"
  if ! gcloud storage buckets describe "gs://${state_bucket}" --project="${project_id}" >/dev/null 2>&1; then
    gcloud storage buckets create "gs://${state_bucket}" --project="${project_id}" --location="${region}" --uniform-bucket-level-access
  fi
  gcloud storage buckets update "gs://${state_bucket}" --versioning >/dev/null

  printf 'terraform {\n  backend "gcs" {}\n}\n' > "${tf_dir}/backend_override.tf"
  terraform -chdir="${tf_dir}" init -reconfigure -backend-config="bucket=${state_bucket}" -backend-config="prefix=aerial/terraform.tfstate"

  export TF_VAR_tailscale_auth_key="${tailscale_auth_key}" TF_VAR_cloudflare_tunnel_token="${cloudflare_tunnel_token}"
  terraform -chdir="${tf_dir}" apply -var="project_id=${project_id}" -var="region=${region}" -var="zone=${zone}" -var="enable_tailscale=${enable_tailscale}"
  unset TF_VAR_tailscale_auth_key TF_VAR_cloudflare_tunnel_token tailscale_auth_key cloudflare_tunnel_token

  local vm_name vm_zone oauth_consent_url oauth_creds_url setup_url="" setup_path preview_url
  vm_name="$(terraform -chdir="${tf_dir}" output -raw vm_name)"
  vm_zone="$(terraform -chdir="${tf_dir}" output -raw vm_zone)"
  oauth_consent_url="$(terraform -chdir="${tf_dir}" output -raw google_oauth_consent_url)"
  oauth_creds_url="$(terraform -chdir="${tf_dir}" output -raw google_oauth_credentials_url)"

  echo "Waiting for ${vm_name} Setup Wizard readiness over IAP SSH..."
  for _ in $(seq 1 60); do
    setup_url="$(gcloud compute ssh "${vm_name}" --zone="${vm_zone}" --project="${project_id}" --tunnel-through-iap --quiet \
      --command="sudo test -s /var/lib/aerial/setup-wizard-url.txt && sudo cat /var/lib/aerial/setup-wizard-url.txt" 2>/dev/null || true)"
    [[ -n "${setup_url}" ]] && break
    sleep 5
  done
  [[ -n "${setup_url}" ]] || { echo "Timed out waiting for Setup Wizard on ${vm_name}." >&2; return 1; }

  setup_path="${setup_url#http://127.0.0.1:8080}"
  preview_url="http://127.0.0.1:8080${setup_path}"
  [[ -z "${WEB_HOST:-}" ]] || preview_url="https://8080-${WEB_HOST}${setup_path}"

  echo "Cloud Shell Web Preview (port 8080): ${preview_url}"
  echo "Google OAuth Consent:     ${oauth_consent_url}"
  echo "Google OAuth Credentials: ${oauth_creds_url}"
  echo "Opening IAP tunnel to NodePort 30090 on localhost:8080 (Ctrl+C to close)..."
  exec gcloud compute ssh "${vm_name}" --zone="${vm_zone}" --project="${project_id}" --tunnel-through-iap -- -N -L 8080:127.0.0.1:30090
}

launch_aerial_gcp "$@"
