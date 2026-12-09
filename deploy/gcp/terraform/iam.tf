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
