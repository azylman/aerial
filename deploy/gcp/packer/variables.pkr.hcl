variable "project_id" {
  type        = string
  description = "GCP project ID where the temporary builder VM runs and the golden image is stored."
}

variable "zone" {
  type        = string
  default     = "us-central1-a"
  description = "GCP zone for the temporary Packer builder VM."
}

variable "network" {
  type        = string
  default     = "default"
  description = "VPC network name for the temporary Packer builder VM."
}

variable "subnetwork" {
  type        = string
  default     = ""
  description = "Optional subnetwork name for the temporary Packer builder VM."
}

variable "source_image_family" {
  type        = string
  default     = "ubuntu-2604-lts-amd64"
  description = "Upstream Ubuntu LTS image family to build from."
}

variable "source_image_project_id" {
  type        = list(string)
  default     = ["ubuntu-os-cloud"]
  description = "GCP project ID(s) hosting the upstream source image."
}

variable "image_family" {
  type        = string
  default     = "aerial-k3s-ubuntu-2604-amd64"
  description = "Output Compute Engine image family for the Aerial k3s golden image."
}

variable "machine_type" {
  type        = string
  default     = "e2-standard-2"
  description = "Machine type used during image baking."
}

variable "disk_size" {
  type        = number
  default     = 50
  description = "Boot disk size in GiB."
}

variable "disk_type" {
  type        = string
  default     = "pd-balanced"
  description = "Boot disk type for the builder VM."
}

variable "use_iap" {
  type        = bool
  default     = true
  description = "Connect to the builder VM over Identity-Aware Proxy (IAP) TCP tunneling."
}

variable "use_internal_ip" {
  type        = bool
  default     = false
  description = "Use only an internal IP address on the builder VM (requires Cloud NAT for outbound internet)."
}

variable "ssh_username" {
  type        = string
  default     = "packer"
  description = "Fallback SSH username when OS Login is not active."
}

variable "make_public" {
  type        = bool
  default     = false
  description = "When true, document/signal that the published image should grant roles/compute.imageUser to allAuthenticatedUsers."
}
