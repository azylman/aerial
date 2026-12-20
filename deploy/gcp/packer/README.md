# Aerial GCP Packer Golden Image

This directory builds a pre-baked Ubuntu 26.04 LTS Compute Engine golden image (`aerial-k3s-ubuntu-2604-amd64`) so new Aerial single-node VMs boot in ~30 seconds instead of downloading binaries at first boot.

## What Is Pre-Baked

### Shared Base (`deploy/packer/scripts/provision-base.sh`)

- **k3s binary (`>= 1.35`)** (`INSTALL_K3S_SKIP_START=true`, `INSTALL_K3S_SKIP_ENABLE=true`, `--disable traefik --disable helm-controller --kubelet-arg=housekeeping-interval=30s`) — required for `ImageVolume` support without baking node-specific certificates or cluster tokens.
- **Host sysctls** (`/etc/sysctl.d/99-apparmor-unconfined.conf` and `/etc/sysctl.d/99-aerial-inotify.conf`).
- **Kubelet & containerd drop-ins**: parallel image pulls (`/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/10-parallel-pulls.conf`), `LimitedSwap` (`/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/20-swap.conf`), and `discard_unpacked_layers = true` (`/var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.d/10-discard-unpacked.toml`).
- **Flux CLI & bootstrap manifests**: `/usr/local/bin/flux`, exported `/opt/aerial/bootstrap/flux-install.yaml`, `/opt/aerial/bootstrap/setup-wizard.yaml`, and optional `/opt/aerial/bootstrap/preboot-flux.yaml`.
- **Pre-seeded containerd images**: Flux controller images (parsed from `flux-install.yaml`) and the four multi-arch `aerial-harness-*` CLI `ImageVolume` images (`agy`, `claude`, `codex`, `muse`) pulled directly into containerd via `k3s crictl pull`.
- **Persistent host directories** (`/var/lib/aerial/{brain-data,ci-cache,codex-auth}` owned by `1000:1000`).

### GCP Overlay (`deploy/gcp/packer/scripts/provision-gcp.sh`)

- **GCP Artifact Registry Kubelet credential provider** (`/var/lib/rancher/credentialprovider/bin/auth-provider-gcp` and `/var/lib/rancher/credentialprovider/config.yaml` matching `*.pkg.dev`, `*.gcr.io`, and `gcr.io` using the GCE metadata server).
- **k3s server config** (`/etc/rancher/k3s/config.yaml` with `disable: [traefik, servicelb, helm-controller]` and credential provider kubelet args).
- **IMDS egress block** (`aerial-block-pod-imds.service` blocking `cni0` pod HTTP/HTTPS traffic to `169.254.169.254`).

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
