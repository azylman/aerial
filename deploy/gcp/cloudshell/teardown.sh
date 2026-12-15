#!/usr/bin/env bash
set -euo pipefail

teardown_aerial_gcp() {
  local project_id="" region="us-central1" zone="" name_prefix="aerial" assume_yes="false"
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --project) project_id="${2:?--project requires a value}"; shift 2 ;;
      --project=*) project_id="${1#*=}"; shift ;;
      --region) region="${2:?--region requires a value}"; shift 2 ;;
      --region=*) region="${1#*=}"; shift ;;
      --zone) zone="${2:?--zone requires a value}"; shift 2 ;;
      --zone=*) zone="${1#*=}"; shift ;;
      --name-prefix) name_prefix="${2:?--name-prefix requires a value}"; shift 2 ;;
      --name-prefix=*) name_prefix="${1#*=}"; shift ;;
      -y|--yes) assume_yes="true"; shift ;;
      -h|--help) echo "Usage: teardown.sh [--project ID] [--region R] [--zone Z] [--name-prefix P] [--yes]"; return 0 ;;
      *) echo "Unknown option: $1" >&2; return 1 ;;
    esac
  done
  zone="${zone:-${region}-a}"
  command -v gcloud >/dev/null 2>&1 || { echo "Missing required command: gcloud" >&2; return 1; }

  [[ -n "${project_id}" ]] || project_id="$(gcloud config get-value project 2>/dev/null || true)"
  [[ -n "${project_id}" && "${project_id}" != "(unset)" ]] || { echo "A valid GCP Project ID is required." >&2; return 1; }

  local vm="${name_prefix}-node" fw="${name_prefix}-allow-iap" subnet="${name_prefix}-subnet" vpc="${name_prefix}-vpc"
  local sa="${vm}@${project_id}.iam.gserviceaccount.com"

  if [[ "${assume_yes}" != "true" ]]; then
    echo "Delete Aerial resources in '${project_id}': VM ${vm} (${zone}), firewall ${fw}, subnet ${subnet} (${region}), VPC ${vpc}, SA ${sa}"
    local confirm=""
    read -rp "Proceed with teardown? [y/N]: " confirm
    [[ "${confirm}" =~ ^[Yy]$ ]] || { echo "Teardown cancelled."; return 0; }
  fi

  echo "[1/5] Deleting VM '${vm}'..."
  gcloud compute instances describe "${vm}" --zone="${zone}" --project="${project_id}" >/dev/null 2>&1 && \
    gcloud compute instances delete "${vm}" --zone="${zone}" --project="${project_id}" --quiet || true

  echo "[2/5] Deleting firewall rule '${fw}'..."
  gcloud compute firewall-rules describe "${fw}" --project="${project_id}" >/dev/null 2>&1 && \
    gcloud compute firewall-rules delete "${fw}" --project="${project_id}" --quiet || true

  echo "[3/5] Deleting subnet '${subnet}'..."
  gcloud compute networks subnets describe "${subnet}" --region="${region}" --project="${project_id}" >/dev/null 2>&1 && \
    gcloud compute networks subnets delete "${subnet}" --region="${region}" --project="${project_id}" --quiet || true

  echo "[4/5] Deleting VPC '${vpc}'..."
  gcloud compute networks describe "${vpc}" --project="${project_id}" >/dev/null 2>&1 && \
    gcloud compute networks delete "${vpc}" --project="${project_id}" --quiet || true

  echo "[5/5] Deleting service account '${sa}'..."
  gcloud iam service-accounts describe "${sa}" --project="${project_id}" >/dev/null 2>&1 && \
    gcloud iam service-accounts delete "${sa}" --project="${project_id}" --quiet || true

  echo "Aerial GCP teardown complete."
}

if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then teardown_aerial_gcp "$@"; fi
