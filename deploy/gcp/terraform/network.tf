locals {
  default_subnet_cidr   = "${join(".", ["10", "96", "0", "0"])}/24"
  effective_subnet_cidr = var.subnet_cidr != "" ? var.subnet_cidr : local.default_subnet_cidr
}

resource "google_compute_network" "aerial_vpc" {
  name                    = "${var.name_prefix}-vpc"
  auto_create_subnetworks = false

  depends_on = [
    google_project_service.cloudresourcemanager,
    google_project_service.apis,
  ]
}

resource "google_compute_subnetwork" "aerial_subnet" {
  name                     = "${var.name_prefix}-subnet"
  ip_cidr_range            = local.effective_subnet_cidr
  region                   = var.region
  network                  = google_compute_network.aerial_vpc.id
  private_ip_google_access = true

  lifecycle {
    precondition {
      condition     = !var.enable_tailscale || !startswith(local.effective_subnet_cidr, "100.64.")
      error_message = "subnet_cidr must not lie inside Tailscale's 100.64.0.0/10 range when enable_tailscale is true."
    }
  }
}

resource "google_compute_router" "aerial_router" {
  count = var.enable_cloud_nat ? 1 : 0

  name    = "${var.name_prefix}-router"
  region  = var.region
  network = google_compute_network.aerial_vpc.id
}

resource "google_compute_router_nat" "aerial_nat" {
  count = var.enable_cloud_nat ? 1 : 0

  name                               = "${var.name_prefix}-nat"
  router                             = google_compute_router.aerial_router[0].name
  region                             = var.region
  nat_ip_allocate_option             = "AUTO_ONLY"
  source_subnetwork_ip_ranges_to_nat = "ALL_SUBNETWORKS_ALL_IP_RANGES"
}

resource "google_tags_tag_key" "aerial_role" {
  parent     = "projects/${var.project_id}"
  short_name = "${var.name_prefix}-role"
  purpose    = "GCE_FIREWALL"
  purpose_data = {
    network = "${var.project_id}/${google_compute_network.aerial_vpc.name}"
  }

  depends_on = [
    google_project_service.cloudresourcemanager,
    google_project_service.apis,
  ]
}

resource "google_tags_tag_value" "aerial_node" {
  parent     = google_tags_tag_key.aerial_role.id
  short_name = "aerial-node"
}

resource "google_compute_network_firewall_policy" "aerial_fw_policy" {
  name        = "${var.name_prefix}-fw-policy"
  description = "Zero-trust Cloud NGFW Global Network Firewall Policy for Aerial single-node k3s"

  depends_on = [
    google_project_service.cloudresourcemanager,
    google_project_service.apis,
  ]
}

resource "google_compute_network_firewall_policy_association" "aerial_fw_assoc" {
  name              = "${var.name_prefix}-fw-assoc"
  attachment_target = google_compute_network.aerial_vpc.id
  firewall_policy   = google_compute_network_firewall_policy.aerial_fw_policy.name
}

resource "google_compute_network_firewall_policy_rule" "allow_iap_ssh" {
  action          = "allow"
  description     = "Allow SSH and Setup Wizard IAP tunnel exclusively from Google Identity-Aware Proxy (IAP)"
  direction       = "INGRESS"
  firewall_policy = google_compute_network_firewall_policy.aerial_fw_policy.name
  priority        = 1000

  target_secure_tags {
    name = google_tags_tag_value.aerial_node.id
  }

  match {
    src_ip_ranges = ["35.235.240.0/20"]

    layer4_configs {
      ip_protocol = "tcp"
      ports       = ["22", "30090"]
    }
  }
}

resource "google_compute_network_firewall_policy_rule" "deny_all_ingress" {
  action          = "deny"
  description     = "Default deny all other ingress traffic to Aerial node"
  direction       = "INGRESS"
  firewall_policy = google_compute_network_firewall_policy.aerial_fw_policy.name
  priority        = 65000

  target_secure_tags {
    name = google_tags_tag_value.aerial_node.id
  }

  match {
    src_ip_ranges = ["0.0.0.0/0"]

    layer4_configs {
      ip_protocol = "all"
    }
  }
}

resource "google_tags_location_tag_binding" "aerial_vm_tag" {
  parent    = "//compute.googleapis.com/projects/${data.google_project.current.number}/zones/${var.zone}/instances/${google_compute_instance.aerial_vm.instance_id}"
  tag_value = google_tags_tag_value.aerial_node.id
  location  = var.zone
}
