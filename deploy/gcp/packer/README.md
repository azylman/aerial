# Aerial GCP Packer Golden Image

This directory builds a pre-baked Ubuntu 26.04 LTS Compute Engine golden image (`aerial-k3s-ubuntu-2604-amd64`) so new Aerial single-node VMs boot in ~30 seconds instead of downloading binaries at first boot.

## What Is Pre-Baked

- **k3s binary** (`INSTALL_K3S_SKIP_START=true`, `INSTALL_K3S_SKIP_ENABLE=true`, `--disable traefik`) — ready to start cleanly on first boot without baking node-specific certificates or cluster tokens.
- **Kubelet parallel image pulls** (`/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-parallel-pulls.conf`).
- **Flux CLI** (`/usr/local/bin/flux`).
- **GCP Artifact Registry Kubelet credential provider** at k3s default paths (`/var/lib/rancher/credentialprovider/bin/auth-provider-gcp` and `/var/lib/rancher/credentialprovider/config.yaml` matching `*.pkg.dev` and `*.gcr.io` using the GCE metadata server).
- **Setup Wizard bootstrap manifest** (`/opt/aerial/bootstrap/setup-wizard.yaml`).
- **Pre-seeded Setup Wizard & CLI harness OCI images** (`aerial-setup-wizard` and the four `aerial-harness-*` CLI ImageVolumes — `agy`, `claude`, `codex`, `muse` — compressed as `.tar.zst` archives in `/var/lib/rancher/k3s/agent/images/` for instant first-boot wizard startup without cold registry pulls).
- **Persistent host directories** (`/var/lib/aerial/{brain-data,ci-cache,codex-auth}` owned by `1000:1000`).

## One-Time GitHub Actions WIF Setup

Run the generic bootstrap script once against your GCP project and GitHub repository (trust is scoped to `refs/heads/main`):

```bash
./deploy/gcp/packer/scripts/setup-wif.sh \
  --project <your-gcp-project-id> \
  --repo <your-github-org>/<your-repo>
```

Then add the printed repository variables under **Settings → Secrets and variables → Actions → Variables**:

- `GCP_WIF_PROVIDER`: Full Workload Identity Provider resource name.
- `GCP_PACKER_SA`: Packer builder Service Account email.
- `GCP_IMAGE_PROJECT`: Target GCP project ID storing the golden images.
- `GCP_IMAGE_PUBLIC` *(optional, default unset/private)*: Set to `true` to automatically grant `roles/compute.imageUser` to `allAuthenticatedUsers` on every scheduled and manual build (requires granting `compute.images.setIamPolicy` to `GCP_PACKER_SA`).

If `GCP_WIF_PROVIDER` is unset (for example on community forks), the `.github/workflows/gcp-packer-image.yml` build job skips gracefully while `packer fmt -check` and `packer validate -syntax-only` still run on PRs (full `packer validate` runs in the authenticated build job).

## Local Validation & Build

```bash
packer fmt -check deploy/gcp/packer
packer init deploy/gcp/packer
packer validate -var="project_id=<your-gcp-project-id>" deploy/gcp/packer
packer build -var="project_id=<your-gcp-project-id>" deploy/gcp/packer
```
