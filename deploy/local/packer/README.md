# Aerial Local VM Packer Image

Builds pre-baked Ubuntu 26.04 LTS + k3s (`>= 1.35`) + Flux + Setup Wizard `.qcow2` images for local desktop VMs (`arm64` and `amd64`) using the Packer QEMU builder.

## Prerequisites

- [Packer](https://developer.hashicorp.com/packer) `>= 1.10.0`
- QEMU (`brew install qemu` on macOS, `sudo apt-get install -y qemu-system-x86 qemu-utils` on Ubuntu)

## Build Locally

```bash
packer init deploy/local/packer

# Apple Silicon (macOS with Hypervisor.framework)
packer build -var arch=arm64 -var accelerator=hvf deploy/local/packer

# Linux x86_64 (with KVM; use accelerator=none if /dev/kvm is unavailable)
packer build -var arch=amd64 -var accelerator=kvm deploy/local/packer
```

Output images are written to `deploy/local/packer/output-aerial-local-<arch>/aerial-k3s-<arch>.qcow2`.

## First-Boot Behavior

Built on top of `deploy/packer/scripts/provision-base.sh` (which pre-bakes `k3s >= 1.35`, sysctls, kubelet/containerd drop-ins, Flux manifests, Setup Wizard manifest, optional `preboot-flux.yaml`, and `crictl`-pulled Flux + harness images) plus `deploy/local/packer/scripts/provision-local.sh`.

On first boot, `aerial-first-boot.service` runs after `k3s.service`:

1. Waits for the local k3s node to register and become `Ready`.
2. Server-side applies `/opt/aerial/bootstrap/flux-install.yaml` if `flux-system` is absent.
3. Writes mode-`0600` `/var/lib/aerial/setup-wizard-url.txt` containing `http://127.0.0.1:30090/setup`.
4. Applies `ConfigMap/setup-wizard-env` with `GATEWAY_PORT=30080`.
5. Applies `/opt/aerial/bootstrap/setup-wizard.yaml` (exposed on NodePort `30090`) if `deployment/setup-wizard` is absent.
6. Waits for Flux CRDs and server-side applies `/opt/aerial/bootstrap/preboot-flux.yaml` when present (unless `/run/aerial-skip-preboot-infra` exists).

`provision-local.sh` also installs `aerial-data-mount.service` (binds the attached Lima data disk at `/mnt/lima-aerial-data` to `/var/lib/aerial` and k3s directories on non-WSL hosts), disables `cloud-init` under WSL2, and enables WSL2 socket proxy units for ports `30080` and `30090`.
