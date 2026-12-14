# Deploy Aerial on Google Cloud

## Overview

This walkthrough provisions a zero-trust, single-node **k3s** Aerial instance on Compute Engine (`e2-custom-medium-8192`, Ubuntu 26.04 LTS, Cloud NGFW + Secure Tags, IAP-only SSH) and tunnels you straight into the First-Boot Setup Wizard.

Click **Start** below to pick a billing-enabled GCP project and run the launcher, or run `./deploy/gcp/cloudshell/launch.sh` directly in the terminal at any time.

## Step 1: Select Project & Launch Aerial

Select or create a billing-enabled Google Cloud project:

<walkthrough-project-setup billing="true"></walkthrough-project-setup>

Then run the Cloud Shell launcher from the repository root (click the **Run in Cloud Shell** icon on the code block below):

```bash
gcloud config set project <walkthrough-project-id/>
./deploy/gcp/cloudshell/launch.sh
```

The script:
1. Verifies your active `gcloud` login and GCP project (prompting you if none is selected).
2. Prompts for region/zone (`us-central1` / `us-central1-a` by default), an optional Tailscale auth key, and an optional Cloudflare Tunnel token.
3. Creates a versioned GCS bucket (`<project>-aerial-tfstate`) with uniform bucket-level access for Terraform state.
4. Runs `terraform apply` in `deploy/gcp/terraform/`, polls the VM over IAP SSH until bootstrap finishes, and opens an IAP tunnel on port `8080`.

## Step 2: Open the Setup Wizard (Port 8080)

Once the launcher prints the Setup Wizard URL and opens the IAP tunnel:

1. Click <walkthrough-editor-spotlight spotlightId="devshell-web-preview-button">Web Preview</walkthrough-editor-spotlight> (top right of Cloud Shell) -> **Preview on port 8080**, or open the printed `https://8080-.../setup` link.
2. Complete the 7-screen Setup Wizard to create your scoped GitHub App, attach your private `aerial-config` repository, verify your Discord bot token, choose your LLM engine, and bootstrap Flux CD.

## Step 3: Optional Google OAuth & Day-2 Operations

- **Optional BYO Google OAuth Setup**: To connect Gmail, Calendar, or Google Tasks, use the project-scoped Google Cloud Console links printed by `launch.sh` (`google_oauth_consent_url` and `google_oauth_credentials_url`) to configure your OAuth consent screen and Desktop/Web OAuth 2.0 client ID.
- **IAP SSH**: Connect anytime without public SSH ports:
  ```bash
  gcloud compute ssh <vm_name> --zone=<zone> --project=<project> --tunnel-through-iap
  ```
- **Private Dashboards & Home LAN via Tailscale**: When `enable_tailscale = true`, `tailscale up --accept-routes` lets you reach `/setup`, Console, and Grafana privately over your Tailnet and lets GCP Aerial reach Home LAN devices through a home Tailscale subnet router with zero port-forwarding.
- **CloudNativePG Backups**: Terraform provisions a versioned GCS bucket (`<project>-<prefix>-cnpg-backups`) with lifecycle retention. Set `enable_cnpg_backup_key = true` if you want Terraform to generate and sync `cnpg-gcs-credentials` into Kubernetes.
- **Pre-Baked Packer Golden Image**: By default, `deploy/gcp/terraform/` boots from the public Aerial golden image (`aerial-public` / `aerial-k3s-ubuntu-2604-amd64`), taking ~1 minute from VM power-on (~2 minutes total including Terraform provisioning) to reach the Setup Wizard (override `image_project` / `image_family` to use a self-hosted image or stock Ubuntu 26.04 LTS). New image releases in the family do not replace an existing VM (`boot_disk[0].initialize_params[0].image` is ignored after initial creation). To intentionally re-image an existing deployment, run `terraform apply -replace=google_compute_instance.aerial_vm` after backing up and verifying restorable data, since replacement destroys and recreates the VM and its boot disk (wiping k3s state and `/var/lib/aerial`).
