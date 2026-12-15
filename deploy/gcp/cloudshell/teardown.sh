#!/usr/bin/env bash
set -euo pipefail

delete_if_exists() {
  local desc_err="" desc_rc=0
  local -a desc_cmd=() del_cmd=()
  while [[ $# -gt 0 && "$1" != "--" ]]; do desc_cmd+=("$1"); shift; done
  shift
  del_cmd=("$@")
  desc_err="$("${desc_cmd[@]}" 2>&1)" || desc_rc=$?
  if [[ "${desc_rc}" -eq 0 ]]; then
    "${del_cmd[@]}"
  elif grep -qiE 'not[ _]found|does not exist' <<<"${desc_err}"; then
    echo "  (not found, skipping)"
  else
    echo "${desc_err}" >&2
    return "${desc_rc}"
  fi
}

teardown_aerial_gcp() {
  local project_id="" region="" zone="" region_explicit="false" zone_explicit="false" name_prefix="aerial" assume_yes="false"
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --project) project_id="${2:?--project requires a value}"; shift 2 ;;
      --project=*) project_id="${1#*=}"; shift ;;
      --region) region="${2:?--region requires a value}"; region_explicit="true"; shift 2 ;;
      --region=*) region="${1#*=}"; region_explicit="true"; shift ;;
      --zone) zone="${2:?--zone requires a value}"; zone_explicit="true"; shift 2 ;;
      --zone=*) zone="${1#*=}"; zone_explicit="true"; shift ;;
      --name-prefix) name_prefix="${2:?--name-prefix requires a value}"; shift 2 ;;
      --name-prefix=*) name_prefix="${1#*=}"; shift ;;
      -y|--yes) assume_yes="true"; shift ;;
      -h|--help) echo "Usage: teardown.sh [--project ID] [--region R] [--zone Z] [--name-prefix P] [--yes]"; return 0 ;;
      *) echo "Unknown option: $1" >&2; return 1 ;;
    esac
  done
  if [[ -n "${zone}" ]]; then
    if [[ -n "${region}" && "${zone%-*}" != "${region}" ]]; then echo "Zone '${zone}' does not match region '${region}'." >&2; return 1; fi
    region="${zone%-*}"
  fi
  command -v gcloud >/dev/null 2>&1 || { echo "Missing required command: gcloud" >&2; return 1; }
  [[ -n "${project_id}" ]] || project_id="$(gcloud config get-value project 2>/dev/null || true)"
  [[ -n "${project_id}" && "${project_id}" != "(unset)" ]] || { echo "A valid GCP Project ID is required." >&2; return 1; }

  local vm="${name_prefix}-node" fw="${name_prefix}-allow-iap" subnet="${name_prefix}-subnet" vpc="${name_prefix}-vpc"
  local sa="${vm}@${project_id}.iam.gserviceaccount.com"
  if [[ "${zone_explicit}" != "true" ]]; then
    local discovered_zone=""
    discovered_zone="$(gcloud compute instances list --project="${project_id}" --filter="name=${vm}" --format='value(zone.basename())' 2>/dev/null | head -n1 || true)"
    if [[ -n "${discovered_zone}" ]]; then
      zone="${discovered_zone}"
      [[ "${region_explicit}" == "true" ]] || region="${zone%-*}"
    fi
  fi
  region="${region:-us-central1}"; zone="${zone:-${region}-a}"

  if [[ "${assume_yes}" != "true" ]]; then
    echo "Delete Aerial resources in '${project_id}': VM ${vm} (${zone}), firewall ${fw}, subnet ${subnet} (${region}), VPC ${vpc}, SA ${sa}"
    local confirm=""
    read -rp "Proceed with teardown? [y/N]: " confirm
    [[ "${confirm}" =~ ^[Yy]$ ]] || { echo "Teardown cancelled."; return 0; }
  fi

  echo "[1/5] Deleting VM '${vm}'..."
  delete_if_exists gcloud compute instances describe "${vm}" --zone="${zone}" --project="${project_id}" -- \
    gcloud compute instances delete "${vm}" --zone="${zone}" --project="${project_id}" --quiet
  echo "[2/5] Deleting firewall rule '${fw}'..."
  delete_if_exists gcloud compute firewall-rules describe "${fw}" --project="${project_id}" -- \
    gcloud compute firewall-rules delete "${fw}" --project="${project_id}" --quiet
  echo "[3/5] Deleting subnet '${subnet}'..."
  delete_if_exists gcloud compute networks subnets describe "${subnet}" --region="${region}" --project="${project_id}" -- \
    gcloud compute networks subnets delete "${subnet}" --region="${region}" --project="${project_id}" --quiet
  echo "[4/5] Deleting VPC '${vpc}'..."
  delete_if_exists gcloud compute networks describe "${vpc}" --project="${project_id}" -- \
    gcloud compute networks delete "${vpc}" --project="${project_id}" --quiet
  echo "[5/5] Deleting service account '${sa}'..."
  local sa_out="" sa_rc=0
  sa_out="$(gcloud iam service-accounts list --project="${project_id}" --filter="email=${sa}" --format='value(email)' 2>&1)" || sa_rc=$?
  if [[ "${sa_rc}" -ne 0 ]]; then
    echo "${sa_out}" >&2
    return "${sa_rc}"
  elif [[ -n "${sa_out}" ]]; then
    gcloud iam service-accounts delete "${sa}" --project="${project_id}" --quiet
  else
    echo "  (not found, skipping)"
  fi
  echo "Aerial GCP teardown complete."
}
if [[ "${BASH_SOURCE[0]}" == "${0}" ]]; then teardown_aerial_gcp "$@"; fi
