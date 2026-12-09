variable "project_id" {
  description = "Google Cloud project ID where Aerial will be deployed."
  type        = string
}

variable "region" {
  description = "Google Cloud region for VPC, subnet, NAT, and GCS backup bucket."
  type        = string
  default     = "us-central1"
}

variable "zone" {
  description = "Google Cloud zone for the Aerial single-node k3s VM."
  type        = string
  default     = "us-central1-a"
}

variable "name_prefix" {
  description = "Resource name prefix for VPC, firewall policy, service account, and VM."
  type        = string
  default     = "aerial"
}

variable "subnet_cidr" {
  description = "CIDR block for the custom VPC subnetwork (defaults to RFC 6598 space to avoid k3s and Home LAN overlap)."
  type        = string
  default     = "100.64.0.0/24"
}

variable "machine_type" {
  description = "GCE machine type for the Aerial single-node k3s VM."
  type        = string
  default     = "e2-custom-medium-8192"
}

variable "boot_disk_size_gb" {
  description = "Boot disk size in GiB for the Aerial VM."
  type        = number
  default     = 50
}

variable "boot_disk_type" {
  description = "Persistent disk type for the Aerial VM boot disk."
  type        = string
  default     = "pd-balanced"
}

variable "image_project" {
  description = "GCP project hosting the boot disk image (default: stock Ubuntu 26.04 LTS; override to use a hosted Aerial Packer golden image)."
  type        = string
  default     = "ubuntu-os-cloud"
}

variable "image_family" {
  description = "GCP image family for the boot disk (default: ubuntu-2604-lts-amd64; override to aerial-k3s-ubuntu-2604-amd64 for golden image)."
  type        = string
  default     = "ubuntu-2604-lts-amd64"
}

variable "enable_cloud_nat" {
  description = "When true, omit the VM external IPv4 and provision Cloud Router + Cloud NAT for outbound internet access."
  type        = bool
  default     = false
}

variable "enable_google_workspace_apis" {
  description = "Enable Gmail, Google Calendar, and Google Tasks APIs in the project for Aerial Google Workspace integration."
  type        = bool
  default     = true
}

variable "image_registry" {
  description = "Container image registry prefix for Aerial workloads (e.g. ghcr.io/azylman or REGION-docker.pkg.dev/PROJECT/REPO)."
  type        = string
  default     = "ghcr.io/azylman"
}

variable "enable_tailscale" {
  description = "Install and connect Tailscale on the VM for private Day-2 dashboard access and GCP-to-Home-LAN subnet routing."
  type        = bool
  default     = false
}

variable "tailscale_auth_key" {
  description = "Tailscale auth key used when enable_tailscale is true."
  type        = string
  sensitive   = true
  default     = ""
}

variable "tailscale_accept_routes" {
  description = "Pass --accept-routes to tailscale up so Aerial can reach Home LAN devices via a home Tailscale subnet router."
  type        = bool
  default     = true
}

variable "cloudflare_tunnel_token" {
  description = "Optional Cloudflare Tunnel token to install cloudflared for web-only dashboard access."
  type        = string
  sensitive   = true
  default     = ""
}

variable "backup_retention_days" {
  description = "Number of days to retain CloudNativePG database backups in the GCS bucket."
  type        = number
  default     = 30
}
