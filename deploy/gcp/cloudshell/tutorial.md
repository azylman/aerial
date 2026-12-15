# Deploy Aerial on Google Cloud

## Overview

This walkthrough provisions a zero-trust, single-node **k3s** Aerial instance on Compute Engine (`e2-standard-2`, Ubuntu 26.04 LTS, custom VPC, IAP-only firewall, Shielded VM) using a zero-prompt `gcloud` quick-launch and tunnels you straight into the First-Boot Setup Wizard.

Click **Start** below to pick a billing-enabled GCP project and run the launcher, or run `./deploy/gcp/cloudshell/launch.sh` directly in the terminal at any time.

## Step 1: Select Project & Launch Aerial

Select or create a billing-enabled Google Cloud project:

<walkthrough-project-setup billing="true"></walkthrough-project-setup>

Then run the Cloud Shell launcher from the repository root (click the **Run in Cloud Shell** icon on the code block below):

```bash
gcloud config set project <walkthrough-project-id/>
./deploy/gcp/cloudshell/launch.sh
```

The script runs with zero prompts (pass `--project`, `--region`, `--zone`, `--machine-type`, or `--name-prefix` to override defaults):
1. Verifies your active `gcloud` login and GCP project (prompting only if no project is configured).
2. Enables `compute.googleapis.com`, `iap.googleapis.com`, and `iam.googleapis.com`.
3. Idempotently provisions the custom VPC (`aerial-vpc`), subnet (`aerial-subnet`), IAP-only firewall rule (`aerial-allow-iap`), least-privilege service account (`aerial-node`), and Shielded Compute Engine VM (`aerial-node`) from the public golden image (`aerial-public/aerial-k3s-ubuntu-2604-amd64`).
4. Polls the VM over IAP SSH until bootstrap finishes and opens an IAP tunnel on port `8080`. Re-running `launch.sh` when `aerial-node` already exists skips provisioning and reconnects straight to the tunnel.

## Step 2: Open the Setup Wizard (Port 8080)

Once the launcher prints the Setup Wizard URL and opens the IAP tunnel:

1. Click <walkthrough-editor-spotlight spotlightId="devshell-web-preview-button">Web Preview</walkthrough-editor-spotlight> (top right of Cloud Shell) -> **Preview on port 8080**, or open the printed `https://8080-.../setup` link.
2. Complete the 7-screen Setup Wizard to create your scoped GitHub App, attach your private `aerial-config` repository, verify your Discord bot token, choose your LLM engine, and bootstrap Flux CD.

## Step 3: Teardown, Optional IaC & Day-2 Operations

- **Tear Down Quick-Launch Resources**: Remove the VM, firewall rule, subnet, VPC, and service account cleanly in dependency order:
  ```bash
  ./deploy/gcp/cloudshell/teardown.sh
  ```
- **Optional Terraform / OpenTofu IaC Path**: For full declarative IaC (Cloud NGFW + Secure Tags, Tailscale, Cloudflare Tunnel, or CloudNativePG GCS backup buckets), use the standalone Terraform module in `deploy/gcp/terraform/`.
- **Optional BYO Google OAuth Setup**: To connect Gmail, Calendar, or Google Tasks, use the project-scoped Google Cloud Console links printed by `launch.sh` to configure your OAuth consent screen and OAuth 2.0 client credentials.
- **IAP SSH**: Connect anytime without public SSH ports:
  ```bash
  gcloud compute ssh aerial-node --zone=us-central1-a --project=<project> --tunnel-through-iap
  ```
