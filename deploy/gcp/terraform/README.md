# Aerial GCP Single-Node Terraform Module

Zero-trust Google Cloud deployment stack for single-node Aerial k3s.

## Architecture Highlights

- **Compute & OS**: `e2-custom-medium-8192` (1 shared vCPU bursting to 2 vCPU, 8 GiB RAM) with a 50 GiB `pd-balanced` boot disk running the public pre-baked Aerial Packer golden image (`aerial-public/aerial-k3s-ubuntu-2604-amd64`), taking ~3 minutes for VM first-boot setup (~5–6 minutes total including Terraform provisioning) to reach the Setup Wizard, or override to stock Ubuntu 26.04 LTS (`ubuntu-os-cloud/ubuntu-2604-lts-amd64`).
- **Zero-Trust Networking**: Custom VPC with Private Google Access and a Cloud NGFW Global Network Firewall Policy paired with IAM-governed Secure Tags (`role=aerial-node`). Default deny-all ingress with SSH allowed exclusively from Google Identity-Aware Proxy (`35.235.240.0/20`). Zero legacy `google_compute_firewall` resources.
- **Hardened VM**: Shielded VM (Secure Boot, vTPM, Integrity Monitoring) + OS Login (`enable-oslogin = "TRUE"`).
- **Automatic Artifact Registry Auth**: Least-privilege VM Service Account with `roles/artifactregistry.reader` and Kubelet `auth-provider-gcp` credential provider pre-configured for `*.pkg.dev`.
- **PostgreSQL Backups**: Versioned GCS bucket with uniform bucket-level access, enforced public access prevention, configurable retention lifecycle, and a dedicated bucket-scoped Service Account (`enable_cnpg_backup_key = true` opts into generating a JSON key stored in Secret Manager and Terraform state and synced into Kubernetes Secret `cnpg-gcs-credentials` in namespace `default`, while pod IMDS HTTP/HTTPS access stays blocked).
- **Optional Day-2 & Home LAN Tunneling**: Enable Tailscale (`enable_tailscale = true` + `tailscale_auth_key`) to reach `/setup`, Console, and Grafana privately over your Tailnet and allow GCP Aerial to reach Home LAN devices via a home Tailscale subnet router (`--accept-routes`). Optionally supply `cloudflare_tunnel_token` for web-only Cloudflare Tunnel access.

## Quickstart

```bash
cd deploy/gcp/terraform
terraform init
terraform apply -var="project_id=YOUR_GCP_PROJECT_ID"
```

After `terraform apply` completes, use the outputs to open the Setup Wizard over IAP:

1. Run `terraform output -raw setup_token_fetch_command` to retrieve your one-time Setup Wizard URL and token.
2. Run `terraform output -raw iap_tunnel_command` in a separate terminal to forward `localhost:8080` to NodePort `30090`.
3. Open the Setup Wizard URL in your browser.

## Boot Image Overrides

By default, Terraform boots from the public pre-baked golden image (`aerial-public/aerial-k3s-ubuntu-2604-amd64`). To use a self-hosted golden image or fall back to stock Ubuntu 26.04 LTS:

```bash
terraform apply \
  -var="project_id=YOUR_GCP_PROJECT_ID" \
  -var="image_project=ubuntu-os-cloud" \
  -var="image_family=ubuntu-2604-lts-amd64"
```

New image releases published to the image family do not replace an existing VM (`boot_disk[0].initialize_params[0].image` is ignored after initial creation). To intentionally re-image an existing VM onto a newer release or different family, run `terraform apply -replace=google_compute_instance.aerial_vm` after backing up and verifying restorable data, since replacement wipes k3s state and `/var/lib/aerial`.

## Key Variables

- `project_id` (required): Target GCP project ID.
- `region` / `zone` (default `us-central1` / `us-central1-a`): Deployment location.
- `machine_type` (default `e2-custom-medium-8192`): GCE machine type.
- `enable_cloud_nat` (default `false`): Omit external IPv4 on the VM and route egress through Cloud Router + Cloud NAT.
- `enable_google_workspace_apis` (default `true`): Enable Gmail, Calendar, and Tasks APIs.
- `image_registry` (default `ghcr.io/azylman`): Container image registry prefix.
- `enable_tailscale` / `tailscale_auth_key` / `tailscale_accept_routes`: Private Tailnet access and Home LAN subnet routing.
- `cloudflare_tunnel_token`: Optional Cloudflare Tunnel service token.
- `backup_retention_days` (default `30`): GCS lifecycle retention for CloudNativePG backups.
