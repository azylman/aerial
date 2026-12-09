variable "arch" {
  type        = string
  default     = "arm64"
  description = "Target guest architecture (arm64 or amd64)."

  validation {
    condition     = contains(["arm64", "amd64"], var.arch)
    error_message = "Arch must be either \"arm64\" or \"amd64\"."
  }
}

variable "accelerator" {
  type        = string
  default     = "hvf"
  description = "QEMU hardware accelerator (hvf, kvm, or none)."

  validation {
    condition     = contains(["hvf", "kvm", "none"], var.accelerator)
    error_message = "Accelerator must be one of \"hvf\", \"kvm\", or \"none\"."
  }
}

variable "iso_url" {
  type        = string
  default     = ""
  description = "Optional override URL for the Ubuntu 26.04 LTS cloud image (.img)."
}

variable "iso_checksum" {
  type        = string
  default     = "file:https://cloud-images.ubuntu.com/releases/26.04/release/SHA256SUMS"
  description = "Checksum or checksum file URL for the Ubuntu 26.04 LTS cloud image."
}

variable "disk_size" {
  type        = string
  default     = "20G"
  description = "Virtual disk size for the output qcow2 image."
}

variable "memory" {
  type        = number
  default     = 4096
  description = "RAM in MiB allocated to the Packer build VM."
}

variable "cpus" {
  type        = number
  default     = 4
  description = "vCPU count allocated to the Packer build VM."
}

variable "output_directory" {
  type        = string
  default     = "output-aerial-local"
  description = "Base directory where the built qcow2 image is written."
}

variable "ssh_username" {
  type        = string
  default     = "ubuntu"
  description = "Ephemeral SSH username provisioned via cloud-init during build."
}

variable "ssh_password" {
  type        = string
  default     = "aerial-packer-build"
  sensitive   = true
  description = "Ephemeral SSH password used only during Packer build (locked on shutdown)."
}

variable "efi_firmware_code" {
  type        = string
  default     = ""
  description = "Optional path to UEFI firmware code image (e.g. Homebrew edk2-aarch64-code.fd on macOS)."
}

variable "efi_firmware_vars" {
  type        = string
  default     = ""
  description = "Optional path to UEFI firmware vars template (e.g. Homebrew edk2-arm-vars.fd on macOS)."
}
