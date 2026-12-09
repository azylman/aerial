data "google_compute_image" "aerial" {
  project = var.image_project
  family  = var.image_family

  depends_on = [google_project_service.apis]
}

locals {
  startup_script = templatefile("${path.module}/templates/startup.sh.tftpl", {
    project_id                 = var.project_id
    image_registry             = var.image_registry
    enable_tailscale           = var.enable_tailscale
    tailscale_secret_id        = local.has_tailscale_key ? google_secret_manager_secret.tailscale_auth_key[0].secret_id : ""
    tailscale_accept_routes    = var.tailscale_accept_routes
    cloudflare_secret_id       = local.has_cloudflare_tok ? google_secret_manager_secret.cloudflare_tunnel_token[0].secret_id : ""
    cnpg_backup_secret_id      = var.enable_cnpg_backup_key ? google_secret_manager_secret.cnpg_backup_sa_key[0].secret_id : ""
    setup_wizard_allowed_hosts = var.setup_wizard_allowed_hosts
  })
}

resource "google_compute_instance" "aerial_vm" {
  name                      = "${var.name_prefix}-node"
  machine_type              = var.machine_type
  zone                      = var.zone
  allow_stopping_for_update = true

  boot_disk {
    initialize_params {
      image = data.google_compute_image.aerial.self_link
      size  = var.boot_disk_size_gb
      type  = var.boot_disk_type
    }
  }

  network_interface {
    subnetwork = google_compute_subnetwork.aerial_subnet.id

    dynamic "access_config" {
      for_each = var.enable_cloud_nat ? [] : [1]
      content {}
    }
  }

  shielded_instance_config {
    enable_secure_boot          = true
    enable_vtpm                 = true
    enable_integrity_monitoring = true
  }

  service_account {
    email  = google_service_account.aerial_vm.email
    scopes = ["https://www.googleapis.com/auth/cloud-platform"]
  }

  metadata = {
    enable-oslogin = "TRUE"
  }

  metadata_startup_script = local.startup_script

  lifecycle {
    ignore_changes = [boot_disk[0].initialize_params[0].image]
  }

  depends_on = [
    google_project_service.apis,
    google_compute_network_firewall_policy_association.aerial_fw_assoc,
    google_compute_router_nat.aerial_nat,
    google_secret_manager_secret_version.tailscale_auth_key,
    google_secret_manager_secret_iam_member.tailscale_auth_key_accessor,
    google_secret_manager_secret_version.cloudflare_tunnel_token,
    google_secret_manager_secret_iam_member.cloudflare_tunnel_token_accessor,
    google_secret_manager_secret_version.cnpg_backup_sa_key,
    google_secret_manager_secret_iam_member.cnpg_backup_sa_key_accessor,
  ]
}
