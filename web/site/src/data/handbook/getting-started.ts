import { type HandbookCategory } from './types';

export const GETTING_STARTED_CATEGORY: HandbookCategory = {
  id: 'getting-started',
  number: 1,
  title: 'Getting Started',
  summary:
    'Learn the closed-loop model, bootstrap a k3s cluster, wire Infisical secrets, configure `config.yaml`, and complete your first hour.',
  pages: [
    {
      id: 'closed-loop-thesis',
      title: 'Architecture & Closed-Loop Thesis',
      summary:
        'Learn how Aerial unifies a self-hosted Kubernetes platform, an autonomous software factory, and a multimodal AI agent into one closed loop.',
      sections: [
        {
          id: 'three-unified-layers',
          title: 'Three Unified Layers',
          lead: 'Aerial combines cluster infrastructure, software delivery, and agent execution inside one Kubernetes cluster.',
          paragraphs: [
            'Most self-hosted stacks separate infrastructure, code automation, and AI chat into isolated tools. Aerial runs all three layers on one shared Kubernetes control plane.',
            'Each layer consumes primitives from the layer below it. The agent builds, tests, and deploys stateful services onto the same cluster that hosts the agent.',
          ],
          bullets: [
            'Application platform: runs Kubernetes (k3s), NGINX Gateway Fabric, PostgreSQL 19 with pgvector, Restate, NATS JetStream, and Infisical.',
            'Software factory: tracks tasks in a dependency graph, runs isolated scratch clones, executes GitHub Actions CI, and reconciles releases through Flux CD.',
            'Multimodal agent: runs pluggable CLI harnesses over Discord, real-time voice, and telephony with hybrid memory and MCP connectors.',
          ],
        },
        {
          id: 'closed-loop-vs-disconnected-tools',
          title: 'Closed Loop Versus Disconnected Tools',
          lead: 'Disconnected tools stop at handoff boundaries that require manual operator intervention.',
          paragraphs: [
            'Standard GitOps homelabs manage manifests well, but they do not author code or triage failing builds. Operators must debug every broken rollout by hand.',
            'Standalone coding orchestrators open pull requests from local shells, but they lack a durable deployment target. Chat assistants answer questions, but they lack durable workflow state.',
            'Aerial closes the loop from issue backlog to live production pod. When CI or automated code review fails, webhook events wake the execution engine to fix the branch.',
          ],
          bullets: [
            'Backlog to code: the agent pulls unblocked tasks from the PostgreSQL-backed dependency graph.',
            'Code to merge: the build orchestrator sequences multi-repository pull requests with Restate virtual objects.',
            'Merge to cluster: GitHub push webhooks trigger immediate Flux CD reconciliation.',
            'Failure to recovery: CI failure webhooks wake the execution engine with failure context for branch remediation.',
          ],
          callout: {
            type: 'note',
            title: 'One Control Plane',
            text: 'Aerial uses the same Restate and NATS JetStream primitives for user turns, scheduled jobs, and multi-PR software builds.',
          },
        },
        {
          id: 'two-repository-gitops',
          title: 'Two-Repository GitOps Separation',
          lead: 'Aerial separates generic platform code from your private configuration across two Git repositories.',
          paragraphs: [
            'The public engine repository holds core Go services, MCP servers, base Kubernetes manifests, and built-in skills. It contains zero personal data or site secrets.',
            'Your private configuration repository holds `config.yaml`, persona rules, channel policies, custom skills, and cluster overlay patches. Flux CD reconciles both repositories into the cluster.',
          ],
          diagram: {
            id: 'two-repo-gitops',
            caption: 'Two-repository GitOps separation reconciled by Flux CD',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'architecture',
          pageId: 'two-repo-gitops',
          label: 'Two-Repo GitOps Philosophy',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'state-and-durability',
          label: 'PostgreSQL 19 & Restate Durable Execution',
          relation: 'explanation',
        },
        {
          categoryId: 'operations',
          pageId: 'observability',
          label: 'Observability (Metrics, Logs & Traces)',
          relation: 'how-to',
        },
        {
          categoryId: 'reference',
          pageId: 'config-yaml-reference',
          label: 'config.yaml Schema Reference',
          relation: 'reference',
        },
      ],
    },
    {
      id: 'cluster-bootstrap',
      title: 'Prerequisites & Cluster Bootstrap',
      summary:
        'Prepare your host, create your private config repo and Discord bot, install on macOS, Windows, Linux, or Google Cloud, launch the Setup Wizard, and tune resource limits.',
      sections: [
        {
          id: 'bootstrap-prerequisites',
          title: 'Host and Account Prerequisites',
          lead: 'Aerial runs on macOS, Windows (WSL2), Linux (Lima VM + KVM), or Google Cloud, with a bare-host native k3s option for dedicated Linux servers.',
          paragraphs: [
            'Choose a desktop installer for local workstation runs, a dedicated Linux host with `curl`, `bash`, and `sudo` for bare-metal or VPS hosting, or 1-Click Google Cloud Shell for zero local hardware.',
            'Create your private configuration repository and Discord bot before opening the Setup Wizard. The wizard handles GitHub App creation via the manifest flow and stores credentials in Kubernetes and Infisical without writing plaintext tokens to Git configuration files.',
          ],
          steps: [
            'Create a private `aerial-config` repository from `azylman/aerial-config-example` on GitHub and copy its repository URL.',
            'Create a Discord application in the Discord Developer Portal and copy the bot token.',
            'Enable Message Content Intent under Privileged Gateway Intents on the Discord Bot tab.',
            'Invite the bot to your Discord server with permissions to read history, send messages, manage threads, attach files, and add reactions.',
          ],
        },
        {
          id: 'desktop-installers',
          title: 'Local VM installers (macOS, Windows, Linux)',
          lead: 'Install Aerial locally on macOS, Windows, or Linux with a single checksum-verified installer command.',
          paragraphs: [
            'Desktop releases bundle a pre-configured local Kubernetes runtime so you can run Aerial without provisioning a separate server. Each installer verifies `SHA256SUMS` against the latest GitHub release before extracting.',
            'On macOS and Windows, the installer launches the desktop app automatically. Click Start inside the app to boot the local cluster, then open `http://127.0.0.1:30090/setup`.',
          ],
          bullets: [
            'macOS (`scripts/install-macos.sh`): requires macOS 13.5+ (`arm64` or `x86_64`; installs Rosetta on Apple Silicon if missing). Installs `Aerial.app` with bundled Lima to `/Applications`.',
            'Windows (`scripts/install-windows.ps1`): requires Windows 10 (Build 19041+) or Windows 11 x64 (`amd64`) with Store WSL2 (`wsl --install --no-distribution` or `wsl --update`). Installs `Aerial.exe` to `%LOCALAPPDATA%\\Programs\\Aerial` and creates a Start Menu shortcut. Windows ARM64 is not supported; Windows 10 below Build 22000 also requires Edge WebView2.',
            'Linux (`scripts/install-linux.sh`): requires Linux (`x86_64` or `arm64`) with read/write `/dev/kvm`, QEMU (`qemu-system-x86_64` or `qemu-system-aarch64` plus `AAVMF_CODE.fd`/`QEMU_EFI.fd` on `arm64`), `qemu-img`, and `ssh`. Installs the headless `aerial` CLI + bundled Lima VM to `~/.local/share/aerial-cli` (symlinked at `~/.local/bin/aerial`). Run `aerial up` to start and `aerial service install` for auto-start on boot.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Install Aerial on macOS or Linux',
              code: `# macOS (Aerial.app + bundled Lima)
curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-macos.sh | bash

# Linux (headless aerial CLI + bundled Lima VM)
curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-linux.sh | bash
aerial up`,
            },
            {
              language: 'powershell',
              caption: 'Install Aerial on Windows (PowerShell with Store WSL2)',
              code: `irm https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-windows.ps1 | iex`,
            },
          ],
          checkpoint:
            'The local cluster boots via Aerial (or `aerial up` on Linux) and the Setup Wizard loads at `http://127.0.0.1:30090/setup`.',
        },
        {
          id: 'quickstart-variables',
          title: 'Quickstart Environment Variables',
          lead: 'Customize `./scripts/quickstart.sh` with optional environment variables for kubeconfig, manifest source, or rollout timeout.',
          paragraphs: [
            'The Linux server quickstart script installs single-node `k3s` (>= 1.35) and the `flux` CLI if missing, runs `flux install`, and deploys the Setup Wizard from `k8s/bootstrap/`.',
            'Optional variables override the kubeconfig path, bootstrap manifest source, and wizard rollout timeout.',
          ],
          tables: [
            {
              caption: 'Optional environment variables accepted by scripts/quickstart.sh',
              headers: ['Variable', 'Required', 'Default', 'Purpose'],
              rows: [
                ['`KUBECONFIG`', 'No', '`$HOME/.kube/config`', 'Target kubeconfig path written after k3s installation'],
                ['`AERIAL_BOOTSTRAP_MANIFESTS`', 'No', '`k8s/bootstrap/` (checkout) or `https://raw.githubusercontent.com/azylman/aerial/main/k8s/bootstrap/setup-wizard.yaml` (`curl | bash`)', 'Local path or URL to the Setup Wizard manifests'],
                ['`AERIAL_WAIT_TIMEOUT`', 'No', '`5m`', 'Maximum wait time for `deployment/setup-wizard` rollout'],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Optional environment variables before running scripts/quickstart.sh',
              code: `# Optional overrides (defaults shown)
export KUBECONFIG="$HOME/.kube/config"
export AERIAL_WAIT_TIMEOUT="5m"`,
            },
          ],
          callout: {
            type: 'tip',
            title: 'Inspect Script Options',
            text: 'Run `./scripts/quickstart.sh --help` to print the current usage and bootstrap stages.',
          },
        },
        {
          id: 'single-node-install',
          title: 'Single-Node Linux Server Bootstrap (Bare-Host Native k3s)',
          lead: 'Run one idempotent command on a dedicated bare-host Linux server or VPS to install native k3s without a VM and launch the Setup Wizard.',
          paragraphs: [
            'Execute the quickstart script on your Linux host. The script checks whether each prerequisite exists before installing or creating resources.',
            'The script disables Traefik during k3s installation so NGINX Gateway Fabric owns LAN and edge ingress routing.',
            'It then runs `flux install`, applies the Setup Wizard (`k8s/bootstrap/`) on NodePort `30090`, waits for `deployment/setup-wizard`, and prints the LAN/localhost URL (with an SSH tunnel and `kubectl port-forward` fallback for firewalled cloud VMs) so you can create your least-privilege GitHub App, verify your Discord bot token, pick your LLM engine (`agy`, `claude`, `codex`, or `muse`), and connect optional addons in the browser.',
          ],
          steps: [
            'Run the quickstart script command shown below.',
            'Wait for the script to install `k3s` and the `flux` CLI if either binary is missing from `PATH`, install Flux controllers, and deploy the Setup Wizard.',
            'Open the printed URL (`http://<lan-ip>:30090/` or the `kubectl port-forward` fallback `http://localhost:8090/`), complete the GitHub App manifest flow and install the App on your private config repo, run the Discord token check, click Bootstrap Cluster, merge the generated bootstrap config PR, and configure your LLM engine.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Bootstrap single-node k3s and launch the Setup Wizard',
              code: `curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash`,
            },
          ],
          checkpoint:
            'Single-node k3s is active, Flux CD is reconciling your private `aerial-config` repository via the Setup Wizard, and the durable execution worker pod reports Ready.',
        },
        {
          id: 'deploy-on-google-cloud',
          title: 'Deploy on Google Cloud (1-Click)',
          lead: 'Provision a zero-trust single-node Aerial k3s VM on Compute Engine from Cloud Shell with zero local hardware or manual Packer builds.',
          paragraphs: [
            'The Cloud Shell launcher (`deploy/gcp/cloudshell/launch.sh`) is a zero-prompt, idempotent `gcloud` quick-launch that provisions an `e2-standard-4` (4 vCPUs / 16 GiB RAM) Shielded Compute Engine VM (~$103/mo on-demand or ~$67/mo with a 1-year CUD) in your GCP project with a custom VPC and IAP-only ingress (zero public ports).',
            'By default, it boots from the public pre-baked golden image (`aerial-public/aerial-k3s-ubuntu-2604-amd64`), which pre-loads Ubuntu 26.04 LTS, `k3s`, the `flux` CLI, the Setup Wizard manifest, and all five core OCI images (`aerial-setup-wizard` plus all four CLI harnesses). Re-running `launch.sh` when the VM already exists skips provisioning and reconnects directly.',
            'Once bootstrap finishes, the launcher prints the Setup Wizard URL and opens an IAP tunnel on port `8080` so you can open the Setup Wizard directly through Cloud Shell Web Preview without exposing public ports.',
          ],
          bullets: [
            '1-Click Cloud Shell quick-launch: run `./deploy/gcp/cloudshell/launch.sh` to provision the VPC, subnet, IAP firewall rule, service account, and Shielded VM with zero prompts, poll VM bootstrap over IAP SSH, and open the Web Preview tunnel on port `8080`.',
            'Clean teardown: run `./deploy/gcp/cloudshell/teardown.sh` to delete all 5 quick-launch resources cleanly in dependency order.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Run the zero-prompt Cloud Shell launcher or teardown',
              code: `# In Google Cloud Shell (zero-prompt quick-launch)
./deploy/gcp/cloudshell/launch.sh

# Tear down quick-launch resources
./deploy/gcp/cloudshell/teardown.sh`,
            },
          ],
          checkpoint:
            'The Shielded VM boots, the IAP tunnel forwards port 8080 to the Setup Wizard service, and the Setup Wizard loads in Cloud Shell Web Preview.',
        },
        {
          id: 'resource-clamping-knobs',
          title: 'Tuning resource limits and build parallelism',
          lead: 'Default manifests and container settings are clamped for a 2-vCPU, 8 GiB single-node cluster; override them in `aerial-config/k8s/cluster-overrides.yaml` when you have more capacity.',
          paragraphs: [
            'Out of the box, Aerial caps worker pod limits, Bazel parallelism, CPU requests, and background polling intervals so the full stack schedules with headroom on a 2-vCPU / 8 GiB host without starving CoreDNS, PostgreSQL, or the k3s control plane.',
            'On a 4+ vCPU workstation, bare-metal server, or multi-node cluster, raise these knobs through declarative patches in your private `aerial-config` repository rather than editing upstream manifests in `aerial/k8s`.',
          ],
          tables: [
            {
              caption: 'Default resource clamping knobs and how to scale them up',
              headers: ['Knob', 'Default (2-vCPU / 8 GiB safe)', 'Source', 'How to give Aerial more capacity'],
              rows: [
                [
                  '`RestateDeployment/eri-restate` container limits',
                  '`cpu: 1500m`, `memory: 3Gi` (`requests`: `100m` / `1Gi`)',
                  '`k8s/core-services.yaml`',
                  'Patch `/spec/template/spec/containers/0/resources/limits` under `Kustomization/aerial-core` (for example `cpu: "4"`, `memory: 8Gi` on 4-vCPU hosts or `cpu: "6"`, `memory: 16Gi` on dedicated nodes).',
                ],
                [
                  'Bazel daemon and build flags (`/etc/bazel.bazelrc`)',
                  '`-Xmx1g`, `--jobs=1`, `--local_resources=cpu=1`, `--local_resources=memory=1024`, `--worker_max_instances=1`, `--local_test_jobs=1`, disk cache `10G`',
                  '`images/base/toolchain.Dockerfile`',
                  'Create a `ConfigMap/bazel-agent-rc` (`bazel.bazelrc` key) with higher heap, jobs, and local resources (plus optional `--remote_cache`) and mount it read-only over `/etc/bazel.bazelrc`.',
                ],
                [
                  'Parallel Bazel verify slots (`BAZEL_SLOTS_MAX`)',
                  '`1` (disk-backed `/data/cache/bazel-slots/agent-aerial`)',
                  '`scripts/verify.sh`',
                  'Add `BAZEL_SLOTS_MAX: "2"` (or higher) to `eri-restate` `env` for concurrent verification runs. On high-RAM nodes, you can also mount a memory-backed `emptyDir` at `/data/bazel-slots`.',
                ],
                [
                  'Baseline pod CPU requests across `k8s/`',
                  '`900m` total across core manifests (`Cluster/postgres-19`: `100m` / `512Mi` req, `2` / `2Gi` limit)',
                  '`k8s/core-services.yaml`, `k8s/infra/`, `k8s/observability-and-mcp.yaml`, `k8s/operators-and-storage.yaml`',
                  'Patch `resources.requests` and `resources.limits` per workload (such as `Cluster/postgres-19` or `Deployment/eri`) in `aerial-config/k8s/cluster-overrides.yaml`.',
                ],
                [
                  'Background sync, scrape, and DNS intervals',
                  'CoreDNS HPA `minReplicas: 1`; ESO `refreshInterval: 15m`; `VMServiceScrape` / `VMStaticScrape` `60s`; `vmalert` `2m`; `perses-config` `10m`; `fluent-bit` `Flush: 5`; Flux `GitRepository` `3m` / `Kustomization` `30m`',
                  '`k8s/namespaces-and-coredns.yaml`, `k8s/operators-and-storage.yaml`, `k8s/observability-and-mcp.yaml`, `k8s/bootstrap/preboot-flux.yaml`',
                  'Patch `HorizontalPodAutoscaler/coredns` to `minReplicas: 2` for HA DNS, or tighten ESO, VictoriaMetrics, and Flux intervals in `aerial-config/k8s/cluster-overrides.yaml`.',
                ],
                [
                  'Local VM and GCP host sizing',
                  'Desktop / Linux CLI: `standard` (`4` vCPUs, `16 GiB` RAM, `60 GiB` disk) auto-clamped down to `compact` (`2` vCPUs, `8 GiB` RAM); GCP: `e2-standard-4`',
                  '`apps/desktop`, `deploy/gcp/cloudshell/launch.sh`',
                  'Run `aerial up --profile standard --cpus <CPUS> --memory <MEMORY_GIB> --disk <DISK_GIB>` (run `aerial reset` before changing `--disk`), or pass `--machine-type <MACHINE_TYPE>` to `launch.sh`.',
                ],
              ],
            },
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Scale up eri-restate limits, Bazel flags, and parallel verify slots in aerial-config/k8s/cluster-overrides.yaml',
              code: `# 1. Define a custom bazel-agent-rc ConfigMap in aerial-config/k8s/
apiVersion: v1
kind: ConfigMap
metadata:
  name: bazel-agent-rc
  namespace: default
data:
  bazel.bazelrc: |
    startup --output_user_root=/opt/bazel-install
    startup --host_jvm_args=-Xmx4g
    common --repository_cache=/data/cache/bazel-repo-cache
    common --repo_contents_cache=/data/cache/bazel-repo-contents
    common --experimental_repository_cache_hardlinks
    common --repo_contents_cache_gc_max_age=0
    build --jobs=4
    build --local_resources=cpu=4
    build --local_resources=memory=4096
    build --worker_max_instances=2
    build --sandbox_base=/tmp
    build --disk_cache=/data/cache/bazel-disk
    build --experimental_disk_cache_gc_max_size=20G
    test --local_test_jobs=2
---
# 2. Patch RestateDeployment/eri-restate under spec.patches on Kustomization/aerial-core
- patch: |-
    - op: add
      path: /spec/template/spec/containers/0/volumeMounts/-
      value:
        mountPath: /etc/bazel.bazelrc
        name: bazel-agent-rc
        subPath: bazel.bazelrc
        readOnly: true
    - op: add
      path: /spec/template/spec/volumes/-
      value:
        name: bazel-agent-rc
        configMap:
          name: bazel-agent-rc
    - op: add
      path: /spec/template/spec/containers/0/env/-
      value:
        name: BAZEL_SLOTS_MAX
        value: "2"
    - op: replace
      path: /spec/template/spec/containers/0/resources/limits
      value:
        cpu: "6"
        memory: 16Gi
  target:
    kind: RestateDeployment
    name: eri-restate
    namespace: default`,
            },
          ],
          checkpoint:
            'After Flux reconciles `aerial-core`, `kubectl get restatedeployment eri-restate -o jsonpath=\'{.spec.template.spec.containers[0].resources.limits}\'` shows your updated CPU and memory limits, and `kubectl exec svc/eri-restate-health -- cat /etc/bazel.bazelrc` reflects `ConfigMap/bazel-agent-rc`.',
        },
        {
          id: 'multi-node-overlays',
          title: 'Scaling With Configuration Overlays',
          lead: 'Scale from one node to a multi-node cluster without forking base engine manifests.',
          paragraphs: [
            'Base manifests in `aerial/k8s` use portable single-node defaults with single-instance PostgreSQL and HTTP-only routes. Add Flux Kustomization patches in `aerial-config/k8s/cluster-overrides.yaml` to enable multi-node features.',
          ],
          bullets: [
            'Set `spec.instances` to `2` on `Cluster/postgres-19` for high-availability database failover.',
            'Add `nodeSelector` and toleration patches to pin GPU inference, storage, or display pods to dedicated nodes.',
            'Configure `barmanObjectStore` on `Cluster/postgres-19` and set `spec.suspend` to `false` on `ScheduledBackup/postgres-19-nightly-backup`.',
            'Patch `Gateway/lan-gateway` with TLS listeners and custom domain `HTTPRoute` rules.',
          ],
        },
      ],
      relatedPages: [
        {
          categoryId: 'architecture',
          pageId: 'two-repo-gitops',
          label: 'Two-Repo GitOps Philosophy',
          relation: 'explanation',
        },
        {
          categoryId: 'operations',
          pageId: 'multi-node-scaling',
          label: 'Multi-Node Scaling (cluster-overrides.yaml)',
          relation: 'how-to',
        },
        {
          categoryId: 'reference',
          pageId: 'tools-cli-reference',
          label: 'Built-in Tools, MCPs & CLI Reference',
          relation: 'reference',
        },
      ],
    },
    {
      id: 'secrets-and-auth',
      title: 'Infisical Secrets & CLI Auth',
      summary:
        'Manage cluster credentials with Infisical machine identities, External Secrets Operator sync, and agent CLI authentication.',
      sections: [
        {
          id: 'infisical-bootstrap-flow',
          title: 'Infisical Vault and Machine Identities',
          lead: 'In-cluster automation initializes Infisical and removes temporary bootstrap secrets automatically.',
          paragraphs: [
            'During initial cluster reconciliation, the Infisical bootstrap job initializes the vault and creates a scoped machine identity. The job stores machine identity credentials in `Secret/infisical-universal-auth`.',
            'The bootstrap job derives your private configuration repository URL from `GitRepository/flux-system`, pushes initial tokens into Infisical, and deletes `Secret/aerial-bootstrap-secrets`.',
          ],
          bullets: [
            'Keep all long-lived API keys and tokens inside Infisical rather than Kubernetes manifests.',
            'Rotate credentials in the Infisical web interface to propagate updates without manual secret edits.',
            'Verify that `Secret/aerial-bootstrap-secrets` no longer exists after initial bootstrap completes.',
          ],
        },
        {
          id: 'external-secrets-sync',
          title: 'External Secrets Operator Sync',
          lead: 'External Secrets Operator projects Infisical entries into scoped per-service Kubernetes Secrets.',
          paragraphs: [
            '`ClusterSecretStore/infisical-cluster` authenticates to Infisical with `Secret/infisical-universal-auth`. Each `ExternalSecret` resource maps specific Infisical keys to one target Kubernetes Secret.',
            'Services mount only the secrets required for their own role. The execution worker strips sensitive environment variables before spawning agent CLI child processes.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Verify ClusterSecretStore and ExternalSecret sync status',
              code: `kubectl get clustersecretstore infisical-cluster
kubectl get externalsecrets -A`,
            },
          ],
          checkpoint:
            '`ClusterSecretStore/infisical-cluster` reports Ready, all `ExternalSecret` resources report `SecretSynced`, and `Secret/aerial-bootstrap-secrets` is gone.',
          callout: {
            type: 'important',
            title: 'Zero Plaintext Git Tokens',
            text: 'Never commit tokens or write `GITHUB_PAT` into `.git/config` on disk. Services pass Git authentication in memory per request.',
          },
        },
        {
          id: 'cli-harness-auth',
          title: 'Authenticating Agent CLI Harnesses',
          lead: 'Provision credentials for the four supported agent CLI harnesses through Infisical and declare `credential_sources` in `config.yaml`.',
          paragraphs: [
            'Aerial supports four pluggable CLI execution harnesses: Google Antigravity (`agy`), Claude Code (`claude`), OpenAI Codex (`codex`), and Muse Code (`muse`).',
            'All deployments share one unified `ghcr.io/azylman/aerial-eri-restate` image and mount a single composable harness OCI `ImageVolume` (`ghcr.io/azylman/aerial-harness-{agy,claude,codex,muse}:latest` at `/opt/harness`, plus optional `ghcr.io/azylman/aerial-toolchain-rust:latest` at `/opt/rust` for local `cargo` builds) to keep fresh pulls lightweight. When changing `engine` in `aerial-config/config.yaml`, ensure `RestateDeployment/eri-restate` in `aerial-config/k8s/cluster-overrides.yaml` mounts the matching `aerial-harness-<engine>` `ImageVolume`.',
            'External Secrets Operator syncs harness credentials from Infisical into mounted files under `/local`. You must also declare `credential_sources` in `config.yaml` so the execution worker loads each mounted file or marks unused harnesses disabled.',
          ],
          steps: [
            'Store `ANTIGRAVITY_OAUTH_TOKEN` in Infisical and set `credential_sources.oauth.path` to `/local/antigravity-oauth-token`.',
            'Store `CLAUDE_CODE_OAUTH_TOKEN` in Infisical to authenticate Claude Code turns.',
            'Store `CODEX_AUTH_JSON` in Infisical and set `credential_sources.codex.path` to `/local/codex-auth.json`.',
            'Store `MUSE_AUTH_JSON` in Infisical and set `credential_sources.muse.path` to `/local/muse-auth.json`.',
            'Set `disabled: true` on any `credential_sources` entry whose secret you have not stored in Infisical.',
            'Set the `engine` field in `aerial-config/config.yaml` to `agy`, `claude`, `codex`, or `muse`.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Declare mounted harness credential paths or disable unused harnesses in config.yaml',
              code: `credential_sources:
  oauth:
    path: /local/antigravity-oauth-token
  codex:
    disabled: true
  muse:
    disabled: true`,
            },
          ],
          checkpoint:
            'All enabled harness credential files exist under `/local`, unused harnesses set `disabled: true`, and `engine` in `config.yaml` matches an enabled harness.',
        },
      ],
      relatedPages: [
        {
          categoryId: 'security',
          pageId: 'secret-redaction',
          label: 'Secret Scrubbing & Telemetry Redaction',
          relation: 'explanation',
        },
        {
          categoryId: 'security',
          pageId: 'github-push-proxy',
          label: 'GitHub Egress & Git Push Proxy',
          relation: 'explanation',
        },
        {
          categoryId: 'reference',
          pageId: 'config-yaml-reference',
          label: 'config.yaml Schema Reference',
          relation: 'reference',
        },
      ],
    },
    {
      id: 'configuration',
      title: 'Configuration Reference (config.yaml)',
      summary:
        'Configure execution engines, effort-tiered models, timezone, admin allowlists, channel wake modes, and MCP servers in config.yaml.',
      sections: [
        {
          id: 'config-resolution-and-lkgc',
          title: 'File Discovery and Safe Reload',
          lead: 'Services load `config.yaml` from your private configuration repository and reload changes live.',
          paragraphs: [
            'A `git-sync` sidecar continuously syncs your private configuration repository into `/share/aerial-config`. Services read `/share/aerial-config/config.yaml` on startup and on every configuration update.',
            'If a commit breaks YAML syntax, the runtime keeps the Last Known Good Configuration in memory. See Upgrades, Backups & LKGC Fallback for recovery steps.',
          ],
          callout: {
            type: 'warning',
            title: 'Non-Secret Settings Only',
            text: 'Store only non-secret operational settings in `config.yaml`. Store API keys, bot tokens, and passwords in Infisical.',
          },
        },
        {
          id: 'core-and-channel-fields',
          title: 'Core Settings and Channel Wake Modes',
          lead: 'Define global defaults at the top level and override interaction policies per Discord channel.',
          paragraphs: [
            'Top-level fields select the execution engine, default model, effort-tier models, local timezone, system alert channel, and admin user IDs.',
            'Each entry under `channels` sets a channel `mode`, `wake_mode`, and optional `effort` tier (`low`, `medium`, or `high`). Use the `default` key as the fallback policy for unlisted channels.',
          ],
          bullets: [
            '`wake_mode: mention`: responds only to explicit @mentions and direct replies.',
            '`wake_mode: classifier`: evaluates messages with the ambient classifier before waking the agent.',
            '`wake_mode: all`: responds to every message posted in the channel or thread.',
            '`admin_users`: grants administrative privileges for infrastructure and repository mutations to listed Discord user IDs.',
          ],
        },
        {
          id: 'mcp-server-registration',
          title: 'MCP Server Registration',
          lead: 'Register Streamable HTTP or stdio Model Context Protocol servers under `mcp_servers`.',
          paragraphs: [
            'Group MCP server definitions under four target categories: `common`, `discord`, `voice`, and `ephemeral`. See Custom MCP Servers & Channel Webhooks for full category scoping and webhook contracts.',
            'Use `server_url` for Streamable HTTP MCP endpoints and `headers` for authorization headers. Use `command` and `args` for local stdio MCP servers.',
          ],
        },
        {
          id: 'synapse-bots-config',
          title: 'Synapse Discord Bot Configuration',
          lead: 'Define every Discord bot under a `bots:` block in `services/synapse/synapse.yaml`.',
          paragraphs: [
            'The `synapse` Discord gateway reads `services/synapse/synapse.yaml` from your private configuration repository. The file must set `restate_url` and list at least one bot under `bots:`.',
            'A missing or empty `bots:` block stops `synapse` at startup with the error `synapse.yaml must define at least one bot under bots:`.',
            'The `aerial` bot reads its token from `DISCORD_TOKEN`, which the base manifest fills from `DISCORD_BOT_TOKEN`. Any other bot reads `DISCORD_TOKEN_<AGENT>` unless you set `token_env`.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Minimal aerial-config/services/synapse/synapse.yaml',
              code: `restate_url: http://restate.aerial:8080
bots:
  aerial: {}`,
            },
          ],
        },
        {
          id: 'complete-config-reference',
          title: 'Complete config.yaml Reference',
          lead: 'Copy this baseline `config.yaml` into your private configuration repository and replace placeholder IDs.',
          paragraphs: [
            'Validate YAML syntax before committing changes to your private configuration repository. Services apply valid updates automatically after Flux CD and `git-sync` pull the commit.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Baseline aerial-config/config.yaml reference',
              code: `engine: agy
model: gemini-2.5-pro
low_effort_model: gemini-2.5-flash
medium_effort_model: gemini-2.5-pro
timezone: America/Los_Angeles
system_channel: aerial-dev
turn_timeout_minutes: 120

# Point each enabled harness at its Infisical-synced /local file,
# or set disabled: true for harnesses without a stored secret.
credential_sources:
  oauth:
    path: /local/antigravity-oauth-token
  codex:
    disabled: true
  muse:
    disabled: true

admin_users:
  - "123456789012345678"

channels:
  default:
    mode: thread
    wake_mode: mention
    effort: high
  aerial-dev:
    mode: thread
    wake_mode: all
    effort: high
  general:
    mode: channel
    wake_mode: classifier
    ambient_wake_threshold: 0.50
    effort: medium
    ignore_bots: true

mcp_servers:
  common:
    kubernetes:
      server_url: http://kubernetes-mcp.aerial/mcp
  discord:
    victoriametrics:
      server_url: http://victoriametrics-mcp.aerial/mcp
  voice: {}
  ephemeral: {}`,
            },
          ],
          checkpoint:
            '`config.yaml` passes YAML validation, `git-sync` pulls the commit into `/share/aerial-config`, and services reload cleanly without a parse alert in `system_channel`.',
        },
      ],
      relatedPages: [
        {
          categoryId: 'reference',
          pageId: 'config-yaml-reference',
          label: 'config.yaml Schema Reference',
          relation: 'reference',
        },
        {
          categoryId: 'using-and-customizing',
          pageId: 'mcp-and-webhooks',
          label: 'Custom MCP Servers & Channel Webhooks',
          relation: 'how-to',
        },
        {
          categoryId: 'operations',
          pageId: 'upgrades-backups-lkgc',
          label: 'Upgrades, Backups & LKGC Fallback',
          relation: 'how-to',
        },
        {
          categoryId: 'security',
          pageId: 'hook-guard-rbac',
          label: 'Pre-Tool hook-guard & Admin RBAC',
          relation: 'explanation',
        },
      ],
    },
    {
      id: 'first-hour',
      title: 'First-Hour Walkthrough',
      summary:
        'Verify Flux reconciliation and pod health, send your first Discord turn, confirm read-only isolation, and watch an automated pull request deploy.',
      sections: [
        {
          id: 'verify-flux-and-pods',
          title: 'Verify Flux Reconciliation and Pods',
          lead: 'Confirm that Flux CD reconciled all Kustomizations and that every core pod reports Ready.',
          paragraphs: [
            'Run the three verification commands below from your cluster host. Resolve any failing `ExternalSecret` or `CrashLoopBackOff` pod before testing Discord interaction.',
          ],
          steps: [
            'Check that all Flux Kustomizations report `Ready=True`.',
            'Check that all `ExternalSecret` resources report `SecretSynced`.',
            'Check that PostgreSQL, NATS JetStream, Restate, and the ingress and worker pods report `Running` and `Ready`.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Check Flux reconciliation, secrets, and pod health',
              code: `flux get kustomizations -A
kubectl get externalsecrets -A
kubectl get pods -A`,
            },
          ],
          checkpoint:
            'Every Flux Kustomization reports `Ready=True`, every `ExternalSecret` reports `SecretSynced`, and all core pods report `Running` and `Ready`.',
        },
        {
          id: 'first-discord-turn',
          title: 'Send Your First Discord Message',
          lead: 'Verify end-to-end Discord gateway delivery, admin recognition, and session persistence.',
          paragraphs: [
            'Open a Discord channel configured in `config.yaml` and mention the bot with a short read-only question. Confirm that the bot displays a typing indicator and posts a reply.',
            'Open the operator console in your browser to inspect the completed turn, active thread state, and tool call trace.',
          ],
          steps: [
            'Add your Discord user ID to `admin_users` in `aerial-config/config.yaml` if you have not added it yet.',
            'Send a message asking the agent to check cluster pod health.',
            'Confirm that the agent queries Kubernetes through MCP and replies in Discord.',
            'Verify that the session transcript appears in the session inspector web UI.',
          ],
          checkpoint:
            'The bot replies in Discord with live cluster pod status, and the completed turn is visible in `/console/`.',
        },
        {
          id: 'verify-readonly-isolation',
          title: 'Verify Workspace Isolation and Scratch Clones',
          lead: 'Confirm that pre-tool hooks and `git-sync` protect live checkouts and route edits through scratch clones.',
          paragraphs: [
            'Aerial protects live checkouts in `/share/aerial` and `/share/aerial-config` with compiled pre-tool hook interceptors and continuous `git-sync` reconciliation. Pre-tool hooks block direct edits to live checkouts, and `git-sync` replaces live files from Git.',
            'The agent runs `./scripts/aerial-pr.sh` inside the execution worker pod. The script clones and pushes through the `egress-proxy` Service (`AERIAL_EGRESS_PROXY_URL`, default `http://egress-proxy.default.svc.cluster.local:4029`). Pass `<GITHUB_OWNER>/<REPO>` to select your own GitHub owner; without an owner, the script reads `github_owner` from `services/vanadis/vanadis.yaml` or the `/share/aerial-config` remote.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Initialize a scratch clone inside the execution worker pod through egress-proxy',
              code: `# Run inside the execution worker pod; the clone goes through egress-proxy on :4029
/share/aerial/scripts/aerial-pr.sh init <GITHUB_OWNER>/aerial-config`,
            },
          ],
          checkpoint:
            'The script creates an isolated scratch directory under `/data/scratch/` on a new feature branch without modifying `/share/aerial-config`.',
        },
        {
          id: 'watch-automated-pr-flow',
          title: 'Watch an Automated Pull Request Flow',
          lead: 'Complete the closed loop by shipping a small configuration change through CI and Flux CD.',
          paragraphs: [
            'Ask the agent in Discord to make a small edit to your private configuration repository. For example, add a channel description or update a persona rule.',
            'The agent creates a scratch clone, runs `./scripts/verify.sh --staged`, and opens a pull request via `./scripts/aerial-pr.sh submit`.',
          ],
          steps: [
            'Watch GitHub Actions CI and automated code review checks run on the pull request.',
            'Confirm that green checks merge the pull request automatically.',
            'Watch GitHub push webhooks trigger Flux CD reconciliation onto the cluster.',
            'Verify that the updated configuration takes effect without restarting pods manually.',
          ],
          checkpoint:
            'CI checks pass, the pull request merges automatically, Flux CD reconciles the commit, and the updated setting takes effect live.',
          callout: {
            type: 'tip',
            title: 'Next Step',
            text: 'Continue to Using & Customizing to author custom `SKILL.md` runbooks, channel policies, and persistent schedules.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'security',
          pageId: 'read-only-workspaces',
          label: 'Read-Only Mounts & Scratch Workspaces',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'ci-cd-gitops',
          label: 'Declarative Migrations, CI & GitOps Deploy',
          relation: 'explanation',
        },
        {
          categoryId: 'using-and-customizing',
          pageId: 'authoring-skills',
          label: 'Authoring SKILL.md Runbooks',
          relation: 'how-to',
        },
        {
          categoryId: 'reference',
          pageId: 'tools-cli-reference',
          label: 'Built-in Tools, MCPs & CLI Reference',
          relation: 'reference',
        },
      ],
    },
  ],
};
