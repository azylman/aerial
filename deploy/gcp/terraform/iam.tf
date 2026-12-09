resource "google_service_account" "aerial_vm" {
  account_id   = "${var.name_prefix}-node"
  display_name = "Aerial k3s Node Service Account"

  depends_on = [google_project_service.apis]
}

resource "google_project_iam_member" "artifact_registry_reader" {
  project = var.project_id
  role    = "roles/artifactregistry.reader"
  member  = "serviceAccount:${google_service_account.aerial_vm.email}"
}

resource "google_storage_bucket" "cnpg_backups" {
  name                        = "${var.project_id}-${var.name_prefix}-cnpg-backups"
  location                    = var.region
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"

  versioning {
    enabled = true
  }

  lifecycle_rule {
    condition {
      age = var.backup_retention_days
    }
    action {
      type = "Delete"
    }
  }

  depends_on = [google_project_service.apis]
}

resource "google_storage_bucket_iam_member" "cnpg_backup_admin" {
  bucket = google_storage_bucket.cnpg_backups.name
  role   = "roles/storage.objectAdmin"
  member = "serviceAccount:${google_service_account.aerial_vm.email}"
}

resource "google_secret_manager_secret" "tailscale_auth_key" {
  count = var.enable_tailscale && var.tailscale_auth_key != "" ? 1 : 0

  secret_id = "${var.name_prefix}-tailscale-auth-key"

  replication {
    auto {}
  }

  depends_on = [google_project_service.apis]
}

resource "google_secret_manager_secret_version" "tailscale_auth_key" {
  count = var.enable_tailscale && var.tailscale_auth_key != "" ? 1 : 0

  secret      = google_secret_manager_secret.tailscale_auth_key[0].id
  secret_data = var.tailscale_auth_key
}

resource "google_secret_manager_secret_iam_member" "tailscale_auth_key_accessor" {
  count = var.enable_tailscale && var.tailscale_auth_key != "" ? 1 : 0

  secret_id = google_secret_manager_secret.tailscale_auth_key[0].id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.aerial_vm.email}"
}

resource "google_secret_manager_secret" "cloudflare_tunnel_token" {
  count = var.cloudflare_tunnel_token != "" ? 1 : 0

  secret_id = "${var.name_prefix}-cloudflare-tunnel-token"

  replication {
    auto {}
  }

  depends_on = [google_project_service.apis]
}

resource "google_secret_manager_secret_version" "cloudflare_tunnel_token" {
  count = var.cloudflare_tunnel_token != "" ? 1 : 0

  secret      = google_secret_manager_secret.cloudflare_tunnel_token[0].id
  secret_data = var.cloudflare_tunnel_token
}

resource "google_secret_manager_secret_iam_member" "cloudflare_tunnel_token_accessor" {
  count = var.cloudflare_tunnel_token != "" ? 1 : 0

  secret_id = google_secret_manager_secret.cloudflare_tunnel_token[0].id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.aerial_vm.email}"
}
