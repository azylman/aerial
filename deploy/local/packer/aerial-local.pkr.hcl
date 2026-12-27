packer {
  required_version = ">= 1.10.0"

  required_plugins {
    qemu = {
      version = "~> 1.1"
      source  = "github.com/hashicorp/qemu"
    }
  }
}

locals {
  iso_url      = var.iso_url != "" ? var.iso_url : "https://cloud-images.ubuntu.com/releases/26.04/release/ubuntu-26.04-server-cloudimg-${var.arch}.img"
  qemu_binary  = var.arch == "arm64" ? "qemu-system-aarch64" : "qemu-system-x86_64"
  machine_type = var.arch == "arm64" ? "virt" : "q35"
  cpu_model    = var.accelerator == "none" ? (var.arch == "arm64" ? "cortex-a72" : "max") : "host"
  vm_name      = "aerial-k3s-${var.arch}.qcow2"
  user_data    = <<-EOF
    #cloud-config
    users:
      - name: ${var.ssh_username}
        sudo: ALL=(ALL) NOPASSWD:ALL
        shell: /bin/bash
        lock_passwd: false
        plain_text_passwd: ${var.ssh_password}
    ssh_pwauth: true
    package_update: false
    package_upgrade: false
  EOF
  meta_data    = <<-EOF
    instance-id: aerial-local-packer-${var.arch}
    local-hostname: aerial-local
  EOF
}

source "qemu" "aerial_local" {
  disk_image       = true
  iso_url          = local.iso_url
  iso_checksum     = var.iso_checksum
  output_directory = "${var.output_directory}-${var.arch}"
  vm_name          = local.vm_name
  format           = "qcow2"
  disk_size        = var.disk_size
  disk_compression = true

  accelerator       = var.accelerator
  qemu_binary       = local.qemu_binary
  machine_type      = local.machine_type
  efi_boot          = var.arch == "arm64"
  efi_firmware_code = var.efi_firmware_code != "" ? var.efi_firmware_code : null
  efi_firmware_vars = var.efi_firmware_vars != "" ? var.efi_firmware_vars : null
  cpus              = var.cpus
  memory            = var.memory
  headless          = true
  net_device        = "virtio-net"
  disk_interface    = "virtio"

  qemuargs = [
    ["-cpu", local.cpu_model],
  ]

  cd_label = "cidata"
  cd_content = {
    "meta-data" = local.meta_data
    "user-data" = local.user_data
  }

  ssh_username     = var.ssh_username
  ssh_password     = var.ssh_password
  ssh_timeout      = var.accelerator == "none" ? "45m" : "15m"
  shutdown_command = "sudo systemctl poweroff"
}

build {
  name    = "aerial-local"
  sources = ["source.qemu.aerial_local"]

  provisioner "file" {
    source      = "${path.root}/../../../k8s/bootstrap/setup-wizard.yaml"
    destination = "/tmp/setup-wizard.yaml"
  }

  provisioner "file" {
    source      = "${path.root}/../../../k8s/bootstrap/preboot-flux.yaml"
    destination = "/tmp/preboot-flux.yaml"
  }

  provisioner "file" {
    source      = "${path.root}/scripts/aerial-prune-cache.sh"
    destination = "/tmp/aerial-prune-cache.sh"
  }

  provisioner "shell" {
    scripts         = ["${path.root}/../../packer/scripts/provision-base.sh", "${path.root}/scripts/provision-local.sh"]
    execute_command = "sudo -E bash '{{.Path}}'"
  }

  post-processor "manifest" {
    output     = "${path.root}/packer-manifest-${var.arch}.json"
    strip_path = true
  }
}
