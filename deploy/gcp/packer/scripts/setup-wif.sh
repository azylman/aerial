#!/usr/bin/env bash
set -euo pipefail

# Configure GitHub Actions WIF and a least-privilege Packer builder SA in GCP.
# Usage: setup-wif.sh --project <GCP_PROJECT_ID> --repo <OWNER/REPO>

setup_gcp_wif() {
  local project_id="${GCP_PROJECT_ID:-}" github_repo="${GITHUB_REPO:-}"
  local pool_id="${WIF_POOL_ID:-github-actions}" provider_id="${WIF_PROVIDER_ID:-github-oidc}"
  local sa_name="${PACKER_SA_NAME:-aerial-packer-builder}"

  while [[ $# -gt 0 ]]; do
    case "$1" in
      --project) project_id="${2:-}"; shift 2 ;;
      --repo) github_repo="${2:-}"; shift 2 ;;
      -h|--help)
        echo "Usage: setup-wif.sh --project <GCP_PROJECT_ID> --repo <OWNER/REPO>"
        exit 0 ;;
      *) echo "Unknown argument: $1" >&2; exit 1 ;;
    esac
  done

  if [[ -z "${project_id}" || -z "${github_repo}" ]]; then
    echo "Error: GCP_PROJECT_ID (--project) and GITHUB_REPO (--repo) are required." >&2
    exit 1
  fi

  local sa_email="${sa_name}@${project_id}.iam.gserviceaccount.com"
  local project_number
  project_number="$(gcloud projects describe "${project_id}" --format='value(projectNumber)')"

  gcloud services enable \
    compute.googleapis.com iam.googleapis.com iamcredentials.googleapis.com \
    iap.googleapis.com cloudresourcemanager.googleapis.com \
    --project="${project_id}"

  if ! gcloud iam workload-identity-pools describe "${pool_id}" \
    --project="${project_id}" --location="global" >/dev/null 2>&1; then
    gcloud iam workload-identity-pools create "${pool_id}" \
      --project="${project_id}" --location="global" --display-name="GitHub Actions"
  fi

  local expected_cond="assertion.repository == '${github_repo}' && assertion.ref == 'refs/heads/main'"
  if ! gcloud iam workload-identity-pools providers describe "${provider_id}" \
    --project="${project_id}" --location="global" \
    --workload-identity-pool="${pool_id}" >/dev/null 2>&1; then
    gcloud iam workload-identity-pools providers create-oidc "${provider_id}" \
      --project="${project_id}" --location="global" \
      --workload-identity-pool="${pool_id}" --display-name="GitHub OIDC" \
      --issuer-uri="https://token.actions.githubusercontent.com" \
      --attribute-mapping="google.subject=assertion.sub,attribute.actor=assertion.actor,attribute.repository=assertion.repository,attribute.ref=assertion.ref" \
      --attribute-condition="${expected_cond}"
  else
    local existing_cond
    existing_cond="$(gcloud iam workload-identity-pools providers describe "${provider_id}" \
      --project="${project_id}" --location="global" \
      --workload-identity-pool="${pool_id}" --format='value(attributeCondition)')"
    if [[ "${existing_cond}" != "${expected_cond}" ]]; then
      echo "Error: existing WIF provider '${provider_id}' has attributeCondition '${existing_cond}', expected '${expected_cond}'." >&2
      exit 1
    fi
  fi

  if ! gcloud iam service-accounts describe "${sa_email}" --project="${project_id}" >/dev/null 2>&1; then
    gcloud iam service-accounts create "${sa_name}" \
      --project="${project_id}" --display-name="Aerial Packer Image Builder"
  fi

  for role in roles/compute.instanceAdmin.v1 roles/compute.osLogin roles/iap.tunnelResourceAccessor; do
    gcloud projects add-iam-policy-binding "${project_id}" \
      --member="serviceAccount:${sa_email}" --role="${role}" --condition=None --quiet >/dev/null
  done

  gcloud iam service-accounts add-iam-policy-binding "${sa_email}" \
    --project="${project_id}" --role="roles/iam.serviceAccountUser" \
    --member="serviceAccount:${sa_email}" --quiet >/dev/null

  gcloud iam service-accounts add-iam-policy-binding "${sa_email}" \
    --project="${project_id}" --role="roles/iam.workloadIdentityUser" \
    --member="principalSet://iam.googleapis.com/projects/${project_number}/locations/global/workloadIdentityPools/${pool_id}/attribute.repository/${github_repo}" \
    --quiet >/dev/null

  cat <<EOF

Configure these GitHub repository variables:
  GCP_WIF_PROVIDER  = projects/${project_number}/locations/global/workloadIdentityPools/${pool_id}/providers/${provider_id}
  GCP_PACKER_SA     = ${sa_email}
  GCP_IMAGE_PROJECT = ${project_id}
EOF
}

setup_gcp_wif "$@"
