data "google_compute_image" "aerial" {
  project = var.image_project
  family  = var.image_family

  depends_on = [google_project_service.apis]
}

locals {
  startup_script = templatefile("${path.module}/templates/startup.sh.tftpl", {
    image_registry          = var.image_registry
    enable_tailscale        = var.enable_tailscale
    tailscale_auth_key      = var.tailscale_auth_key
    tailscale_accept_routes = var.tailscale_accept_routes
    cloudflare_tunnel_token = var.cloudflare_tunnel_token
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

  depends_on = [
    google_project_service.apis,
    google_compute_network_firewall_policy_association.aerial_fw_assoc,
  ]
}
