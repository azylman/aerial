packer {
  required_version = ">= 1.10.0"

  required_plugins {
    googlecompute = {
      version = "~> 1.1"
      source  = "github.com/hashicorp/googlecompute"
    }
  }
}

locals {
  image_timestamp = formatdate("YYYYMMDDhhmmss", timestamp())
  image_name      = "${var.image_family}-${local.image_timestamp}"
}

source "googlecompute" "aerial_k3s" {
  project_id              = var.project_id
  zone                    = var.zone
  network                 = var.network
  subnetwork              = var.subnetwork != "" ? var.subnetwork : null
  source_image_family     = var.source_image_family
  source_image_project_id = var.source_image_project_id
  machine_type            = var.machine_type
  disk_size               = var.disk_size
  disk_type               = var.disk_type

  use_iap                         = var.use_iap
  use_internal_ip                 = var.use_internal_ip
  omit_external_ip                = var.use_internal_ip
  disable_default_service_account = true
  use_os_login                    = true
  enable_secure_boot              = true
  enable_vtpm                     = true
  enable_integrity_monitoring     = true

  ssh_username = var.ssh_username

  image_family      = var.image_family
  image_name        = local.image_name
  image_description = "Aerial pre-baked Ubuntu 26.04 LTS + k3s + Flux golden image"
  image_labels = {
    app        = "aerial"
    managed_by = "packer"
  }
}

build {
  name    = "aerial-k3s"
  sources = ["source.googlecompute.aerial_k3s"]

  provisioner "file" {
    source      = "${path.root}/../../../k8s/bootstrap/setup-wizard.yaml"
    destination = "/tmp/setup-wizard.yaml"
  }

  provisioner "file" {
    source      = "${path.root}/../../../k8s/bootstrap/preboot-flux.yaml"
    destination = "/tmp/preboot-flux.yaml"
  }

  provisioner "shell" {
    scripts         = ["${path.root}/../../packer/scripts/provision-base.sh", "${path.root}/scripts/provision-gcp.sh"]
    execute_command = "sudo -E bash '{{.Path}}'"
  }

  post-processor "manifest" {
    output     = "${path.root}/packer-manifest.json"
    strip_path = true
  }
}
