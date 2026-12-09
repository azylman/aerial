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

On first boot, `aerial-first-boot.service` runs after `k3s.service`:

1. Waits for the local k3s node to become `Ready`.
2. Server-side applies `/opt/aerial/bootstrap/flux-install.yaml` if `flux-system` is absent.
3. Creates `Secret/setup-wizard-token` in `default` with a random 32-byte hex token if absent.
4. Writes mode-`0600` `/var/lib/aerial/setup-wizard-url.txt` containing `http://127.0.0.1:30090/setup?token=<token>`.
5. Applies `/opt/aerial/bootstrap/setup-wizard.yaml` (exposed on NodePort `30090`).
