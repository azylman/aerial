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
  description = "Optional CIDR block for the custom VPC subnetwork. Defaults to an RFC 1918 /24 outside k3s and Tailscale ranges."
  type        = string
  default     = ""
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
  description = "GCP project hosting the boot disk image (default: public Aerial Packer golden image project; override to ubuntu-os-cloud for stock Ubuntu 26.04 LTS)."
  type        = string
  default     = "aerial-public"
}

variable "image_family" {
  description = "GCP image family for the boot disk (default: aerial-k3s-ubuntu-2604-amd64 golden image; override to ubuntu-2604-lts-amd64 for stock Ubuntu)."
  type        = string
  default     = "aerial-k3s-ubuntu-2604-amd64"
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

variable "enable_cnpg_backup_key" {
  description = "Opt-in to create a dedicated CloudNativePG backup Service Account JSON key (stored in Secret Manager and Terraform state) and sync it into Kubernetes Secret cnpg-gcs-credentials. Keep false when org policy iam.disableServiceAccountKeyCreation is enforced."
  type        = bool
  default     = false
}

variable "setup_wizard_allowed_hosts" {
  description = "Optional comma-separated hostnames to pre-seed into ConfigMap/setup-wizard-env ALLOWED_HOSTS on first boot (e.g. Cloud Shell web preview host) to avoid a post-boot pod restart."
  type        = string
  default     = ""
}
