data "google_project" "current" {
  project_id = var.project_id
}

locals {
  base_apis = toset([
    "compute.googleapis.com",
    "iap.googleapis.com",
    "iam.googleapis.com",
    "cloudresourcemanager.googleapis.com",
    "storage.googleapis.com",
    "artifactregistry.googleapis.com",
  ])

  workspace_apis = var.enable_google_workspace_apis ? toset([
    "gmail.googleapis.com",
    "calendar-json.googleapis.com",
    "tasks.googleapis.com",
  ]) : toset([])

  secretmanager_apis = (var.enable_tailscale && var.tailscale_auth_key != "") || var.cloudflare_tunnel_token != "" ? toset([
    "secretmanager.googleapis.com",
  ]) : toset([])

  enabled_apis = setunion(local.base_apis, local.workspace_apis, local.secretmanager_apis)
}

resource "google_project_service" "apis" {
  for_each = local.enabled_apis

  project            = var.project_id
  service            = each.value
  disable_on_destroy = false
}
