# Aerial GCP Packer Golden Image

This directory builds a pre-baked Ubuntu 26.04 LTS Compute Engine golden image (`aerial-k3s-ubuntu-2604-amd64`) so new Aerial single-node VMs boot in ~30 seconds instead of downloading binaries at first boot.

## What Is Pre-Baked

- **k3s binary** (`INSTALL_K3S_SKIP_START=true`, `INSTALL_K3S_SKIP_ENABLE=true`, `--disable traefik`) — ready to start cleanly on first boot without baking node-specific certificates or cluster tokens.
- **Kubelet parallel image pulls** (`/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-parallel-pulls.conf`).
- **Flux CLI** (`/usr/local/bin/flux`).
- **GCP Artifact Registry Kubelet credential provider** (`/var/lib/rancher/k3s/agent/bin/auth-provider-gcp` and `/var/lib/rancher/k3s/agent/etc/credential-provider-config.yaml` matching `*.pkg.dev` and `*.gcr.io`).
- **Setup Wizard bootstrap manifest** (`/opt/aerial/bootstrap/setup-wizard.yaml`).
- **Persistent host directories** (`/var/lib/aerial/{brain-data,ci-cache,codex-auth}` owned by `1000:1000`).

## One-Time GitHub Actions WIF Setup

Run the generic bootstrap script once against your GCP project and GitHub repository:

```bash
./deploy/gcp/packer/scripts/setup-wif.sh \
  --project <your-gcp-project-id> \
  --repo <your-github-org>/<your-repo>
```

Then add the printed repository variables under **Settings → Secrets and variables → Actions → Variables**:

- `GCP_WIF_PROVIDER`: Full Workload Identity Provider resource name.
- `GCP_PACKER_SA`: Packer builder Service Account email.
- `GCP_IMAGE_PROJECT`: Target GCP project ID storing the golden images.

If `GCP_WIF_PROVIDER` is unset (for example on community forks), the `.github/workflows/gcp-packer-image.yml` build job skips gracefully while `packer fmt` and `packer validate` still run.

## Optional: Publish Publicly

To allow any authenticated GCP user to launch VMs from your golden image family, grant `roles/compute.imageUser` to `allAuthenticatedUsers` on the built image (or pass `make_public=true` in `workflow_dispatch`):

```bash
gcloud compute images add-iam-policy-binding <image-name> \
  --project=<your-gcp-project-id> \
  --member=allAuthenticatedUsers \
  --role=roles/compute.imageUser
```

## Local Validation & Build

```bash
packer fmt -check deploy/gcp/packer
packer init deploy/gcp/packer
packer validate -var="project_id=<your-gcp-project-id>" deploy/gcp/packer
packer build -var="project_id=<your-gcp-project-id>" deploy/gcp/packer
```
