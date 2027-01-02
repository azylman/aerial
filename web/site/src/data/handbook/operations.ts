import type { HandbookCategory } from './types';

export const OPERATIONS_CATEGORY: HandbookCategory = {
  id: 'operations',
  number: 3,
  title: 'Day-2 Operations',
  summary:
    'Monitor unified telemetry, scale across heterogeneous nodes, run upgrades and backups with LKGC fallback, and troubleshoot issues.',
  pages: [
    {
      id: 'observability',
      title: 'Observability (Metrics, Logs & Traces)',
      summary:
        'Unified telemetry with VictoriaMetrics, VictoriaLogs, VictoriaTraces, OpenTelemetry, and Perses.',
      sections: [
        {
          id: 'telemetry-stack-overview',
          title: 'Unified LAN-Only Telemetry Stack',
          lead: 'Aerial collects metrics, logs, and distributed traces in one local stack.',
          paragraphs: [
            'The observability stack runs inside the private cluster network. The edge gateway never exposes VictoriaMetrics, VictoriaLogs, or VictoriaTraces to the internet.',
            'Three Victoria backends store all telemetry on persistent volumes. Perses queries VictoriaMetrics through pre-provisioned datasources in `k8s/observability-and-mcp.yaml`.',
          ],
          bullets: [
            'VictoriaMetrics stores Prometheus-compatible metrics from `VMServiceScrape` and `VMStaticScrape` rules.',
            'VictoriaLogs stores container logs and node journald logs shipped by the Fluent Bit DaemonSet.',
            'VictoriaTraces stores OpenTelemetry spans forwarded by the OpenTelemetry Collector.',
            'Perses renders system dashboards and custom dashboards from the private config repository.',
          ],
          callout: {
            type: 'note',
            title: 'Automatic Secret Redaction',
            text: 'Fluent Bit and the OpenTelemetry Collector scrub secret values from `shared-secrets` before telemetry reaches storage.',
          },
        },
        {
          id: 'built-in-web-dashboards',
          title: 'Built-In Web Dashboards',
          lead: 'Inspect live agent turns, build pipelines, workflows, and telemetry through built-in LAN web interfaces.',
          paragraphs: [
            'The LAN gateway exposes core operational web interfaces on standard HTTP paths out of the box.',
            'Additional cluster management interfaces run in the base manifests and are accessible via `kubectl port-forward` or a LAN gateway overlay in your private config repository.',
          ],
          tables: [
            {
              caption: 'Built-in operational web dashboards and access paths',
              headers: ['Route / Access', 'Dashboard', 'Purpose'],
              rows: [
                ['`/`', 'Console Startpage', 'Service discovery portal and live widgets for cluster links and health status'],
                ['`/setup/` (gateway) or `:30090/` (direct NodePort)', 'Setup Wizard & Day-2 Hub', 'Connect or update Discord, GitHub config repo, CLI engines, remote access, and addons'],
                ['`/console/`', 'Operator Console', 'Live agent turns, multi-PR build pipelines, schedules, and semantic memory'],
                ['`/perses/`', 'Perses', 'Lightweight file-backed dashboards over VictoriaMetrics'],
                ['`/restate/`', 'Restate UI', 'Durable workflow journals and invocation state'],
                ['`/docs/`', 'Docs Portal', 'In-cluster architecture guides and runbooks'],
                ['`kubectl port-forward` or LAN overlay', 'Vikunja', 'Shared multi-agent task board'],
                ['`kubectl port-forward` or LAN overlay', 'Infisical', 'Secret management and credential rotation UI'],
              ],
            },
          ],
        },
        {
          id: 'metrics-and-alerting',
          title: 'Metrics Scraping and Anomaly Alerts',
          lead: 'Declarative scrape rules and alert rules monitor every cluster service.',
          paragraphs: [
            'The VictoriaMetrics operator discovers metrics endpoints automatically. Add a `VMServiceScrape` or `VMStaticScrape` manifest to monitor a new workload.',
            'The alert evaluator checks `VMRule` manifests such as `aerial-observability-rules` on a fixed interval. Alert rules detect stalled queues, database errors, and ingestion drops.',
          ],
          steps: [
            'Run `kubectl get vmservicescrape,vmstaticscrape` to list active scrape targets.',
            'Run `kubectl get vmrule` to inspect loaded alert rule groups.',
            'Open Perses on the LAN gateway to view the provisioned system dashboards.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Inspect active VictoriaMetrics scrape rules and alert rules',
              code: `kubectl get vmservicescrape,vmstaticscrape,vmrule -n default`,
            },
          ],
          checkpoint:
            'All `VMServiceScrape`, `VMStaticScrape`, and `VMRule` objects appear in `default`, and Perses displays live series from VictoriaMetrics.',
        },
        {
          id: 'logs-and-traces',
          title: 'Log Ingestion and Distributed Tracing',
          lead: 'Fluent Bit and OpenTelemetry trace each request from ingress to completion.',
          paragraphs: [
            'Fluent Bit tails container logs and systemd journal entries on every node. The DaemonSet enriches each line with Kubernetes namespace and container metadata.',
            'Services emit OpenTelemetry spans over OTLP to the OpenTelemetry Collector. Operators correlate slow turns across the ingress service, execution engine, and database.',
          ],
          steps: [
            'Filter VictoriaLogs queries by `kubernetes.container_name` and `kubernetes.namespace_name`.',
            'Search VictoriaTraces by service name, operation name, or minimum span duration.',
            'Correlate a trace ID from a service log line to inspect its full span waterfall.',
          ],
          codeSnippets: [
            {
              language: 'logsql',
              caption: 'Query recent error logs for a namespace in VictoriaLogs',
              code: `kubernetes.namespace_name:="default" AND (level:="error" OR "ERROR") | stats by (kubernetes.container_name) count()`,
            },
          ],
          checkpoint:
            'VictoriaLogs returns container counts for matching log lines, and VictoriaTraces displays the correlated span waterfall.',
        },
        {
          id: 'agent-mcp-telemetry',
          title: 'Querying Telemetry via MCP',
          lead: 'Operators and AI agents inspect the same live telemetry through MCP servers.',
          paragraphs: [
            'Aerial runs dedicated Streamable HTTP MCP servers for VictoriaMetrics, VictoriaLogs, and VictoriaTraces. Agents call these MCP tools during incident triage.',
            'Read-only MCP access lets agents check pod metrics, search LogsQL streams, and inspect trace latencies without direct shell access.',
          ],
          bullets: [
            'Use `victoriametrics` MCP tools (`query`, `query_range`, `alerts`) to inspect metric series and firing alerts.',
            'Use `victorialogs` MCP tools (`query`, `stats_query`, `hits`) to search structured container logs.',
            'Use `victoriatraces` MCP tools (`services`, `traces`, `trace`) to inspect distributed request timings.',
          ],
        },
      ],
      relatedPages: [
        {
          categoryId: 'architecture',
          pageId: 'gateway-routing',
          label: 'Gateway Routing & Service Discovery',
          relation: 'explanation',
        },
        {
          categoryId: 'security',
          pageId: 'secret-redaction',
          label: 'Secret Scrubbing & Telemetry Redaction',
          relation: 'explanation',
        },
        {
          categoryId: 'operations',
          pageId: 'troubleshooting',
          label: 'Troubleshooting & Recovery',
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
      id: 'multi-node-scaling',
      title: 'Multi-Node Scaling (cluster-overrides.yaml)',
      summary:
        'Expanding from a single node to dedicated storage, GPU compute, and kiosk nodes via declarative overrides.',
      sections: [
        {
          id: 'heterogeneous-node-roles',
          title: 'Heterogeneous Cluster Topology',
          lead: 'Aerial starts on one node and scales to specialized nodes without rewriting base manifests.',
          paragraphs: [
            'A single k3s node runs the entire platform during initial setup. As workloads grow, join dedicated nodes for storage, GPU inference, or display kiosks.',
            'Base manifests in the core repository stay hardware-agnostic. Your private config repository applies node placement rules through Kustomize overlays.',
          ],
          tables: [
            {
              caption: 'Recommended node roles for multi-node cluster scaling',
              headers: ['Node Role', 'Labels / Taints', 'Primary Workloads'],
              rows: [
                ['Storage Node', '`compute-tier=standard`, `storage-tier=nvme`', 'PostgreSQL 19, Restate, NATS JetStream, remote build cache, and stateful volumes'],
                ['GPU Compute Node', '`compute-tier=performance`', 'Local speech synthesis and recognition, embeddings, ambient LLM inference, and CI runners'],
                ['Kiosk Node', 'Taint `role=kiosk:NoSchedule`', 'Browser display, microphone capture, wake-word detection, and local WebRTC streaming'],
              ],
            },
          ],
        },
        {
          id: 'node-labels-and-taints',
          title: 'Applying Node Labels and Taints',
          lead: 'Kubernetes labels and taints route workloads to the correct physical host.',
          paragraphs: [
            'Label each joined k3s agent node with its hardware tier. Add taints to dedicated nodes so general workloads do not schedule onto them.',
            'Verify node labels and taints before you commit placement patches to the private config repository.',
          ],
          steps: [
            'Run `kubectl label node` to assign `compute-tier` and `storage-tier` labels.',
            'Run `kubectl taint node` to reserve a kiosk node for display workloads.',
            'Run `kubectl get nodes --show-labels` to confirm all labels.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Label a storage node and taint a dedicated kiosk node',
              code: `kubectl label node storage-node compute-tier=standard storage-tier=nvme
kubectl label node gpu-node compute-tier=performance
kubectl taint node kiosk-node role=kiosk:NoSchedule`,
            },
          ],
          checkpoint:
            '`kubectl get nodes --show-labels` displays `compute-tier` and `storage-tier` labels, and `kubectl describe node kiosk-node` shows the `role=kiosk:NoSchedule` taint.',
        },
        {
          id: 'declarative-cluster-overrides',
          title: 'Declarative Placement & Multi-Node Overlays',
          lead: 'Keep node selectors, HA settings, and resource overrides in `aerial-config/k8s/cluster-overrides.yaml`.',
          paragraphs: [
            'Base manifests in `aerial/k8s` stay portable with single-node defaults, single-instance PostgreSQL, and HTTP-only routes. Define Flux Kustomization patches in your private `aerial-config/k8s/cluster-overrides.yaml` instead of editing upstream manifests.',
            'Flux CD reconciles the overlay automatically after you push the patch. Existing stateful workloads on `local-path` volumes require data migration before you change placement (for `postgres-19`, add a replica on the storage node and switch over, or restore a backup onto the new node).',
          ],
          bullets: [
            'Set `spec.instances` to `2` on `Cluster/postgres-19` for high-availability database failover.',
            'Add `nodeSelector` and toleration patches to pin GPU inference, storage, or display pods to dedicated nodes.',
            'Configure `barmanObjectStore` on `Cluster/postgres-19` and set `spec.suspend` to `false` on `ScheduledBackup/postgres-19-nightly-backup`.',
            'Patch `Gateway/lan-gateway` with TLS listeners and custom domain `HTTPRoute` rules.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Example Kustomize patch for a new or migrated PostgreSQL cluster on the NVMe storage node',
              code: `apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: postgres-19
  namespace: default
spec:
  affinity:
    nodeSelector:
      storage-tier: nvme`,
            },
          ],
          callout: {
            type: 'warning',
            title: 'Local-Path Volumes Do Not Move',
            text: 'A `local-path` PersistentVolume stays bound to its original node. Applying a `nodeSelector` patch to an existing single-instance database or stateful workload leaves the pod Pending until you migrate its data.',
          },
        },
        {
          id: 'resource-clamping-knobs',
          title: 'Tuning Resource Limits and Build Parallelism',
          lead: 'Default manifests are clamped for a 2-vCPU, 8 GiB single-node cluster; raise them in `aerial-config/k8s/cluster-overrides.yaml` on larger hosts.',
          paragraphs: [
            'Out of the box, Aerial caps worker pod limits, Bazel parallelism, CPU requests, and background polling intervals so the full stack schedules with headroom on a 2-vCPU / 8 GiB host without starving CoreDNS, PostgreSQL, or the k3s control plane.',
            'On a 4+ vCPU workstation, bare-metal server, or multi-node cluster, raise these knobs through declarative patches in `aerial-config/k8s/cluster-overrides.yaml`.',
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
                  'Bazel build flags (`/etc/bazel.bazelrc`)',
                  '`--jobs=1`, `--local_resources=cpu=1`, `--local_resources=memory=1024`, `--worker_max_instances=1`, `--local_test_jobs=1`, disk cache `3G` (`arm64` also sets `startup --output_user_root=/opt/bazel-install` and `-Xmx1g`)',
                  '`images/base/toolchain.Dockerfile`',
                  'Create a `ConfigMap/bazel-agent-rc` (`bazel.bazelrc` key) with higher jobs and local resources (plus optional `--remote_cache`) and mount it read-only over `/etc/bazel.bazelrc`.',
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
                  'Profiles: `compact` (`2` vCPUs, `8 GiB` RAM) and `standard` (`4` vCPUs, `16 GiB` RAM, `60 GiB` disk; auto-clamps to `compact` on smaller hosts). GCP: `e2-standard-4`',
                  '`apps/desktop`, `deploy/gcp/cloudshell/launch.sh`',
                  'Run `aerial up --profile compact|standard --cpus <CPUS> --memory <MEMORY_GIB> --disk <DISK_GIB>` (run `aerial reset` before changing `--disk`), or pass `--machine-type <MACHINE_TYPE>` to `launch.sh`.',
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
    # On arm64 (Java Bazel fallback), also set:
    # startup --output_user_root=/opt/bazel-install
    # startup --host_jvm_args=-Xmx4g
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
          id: 'verifying-workload-placement',
          title: 'Verifying Pod Distribution',
          lead: 'Confirm that StatefulSets, databases, and GPU pods land on the intended nodes.',
          paragraphs: [
            'After Flux reconciles the overlay, check pod placement across every node. Confirm that persistent volumes bind on the storage node.',
          ],
          steps: [
            'Run `kubectl get pods -o wide` to inspect the assigned node for each pod.',
            'Run `kubectl get pvc` to confirm all persistent volume claims show `Bound` status.',
            'Run `kubectl describe pod <POD_NAME>` if a pod stays `Pending` due to an unmatched selector or taint.',
          ],
          checkpoint:
            'Every pod runs on its intended hardware-tier node and all persistent volume claims report `Bound`.',
        },
      ],
      relatedPages: [
        {
          categoryId: 'getting-started',
          pageId: 'cluster-bootstrap',
          label: 'Prerequisites & Cluster Bootstrap',
          relation: 'tutorial',
        },
        {
          categoryId: 'architecture',
          pageId: 'two-repo-gitops',
          label: 'Two-Repo GitOps Philosophy',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'gateway-routing',
          label: 'Gateway Routing & Service Discovery',
          relation: 'explanation',
        },
      ],
    },
    {
      id: 'upgrades-backups-lkgc',
      title: 'Upgrades, Backups & LKGC Fallback',
      summary:
        'Safe rolling upgrades, PostgreSQL backup strategies, and Last Known Good Configuration recovery.',
      sections: [
        {
          id: 'gitops-rolling-upgrades',
          title: 'Safe Rolling Upgrades via GitOps',
          lead: 'Flux CD applies image updates and manifest changes with zero manual `kubectl` edits.',
          paragraphs: [
            'Every service upgrade flows through Git. CI builds and pushes container images, updates the image tag ConfigMap, and triggers Flux reconciliation.',
            'Kubernetes performs a rolling update for each Deployment. Readiness probes verify the new pod before Kubernetes terminates the old pod.',
          ],
          steps: [
            'Check `flux get kustomizations` to confirm the latest commit reconciled.',
            'Run `kubectl rollout status deployment/<DEPLOYMENT_NAME>` to watch a live rollout.',
            'Revert the Git commit to roll back a bad release cleanly.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Reconcile core releases (aerial-core) or config changes (aerial-config)',
              code: `flux reconcile kustomization aerial-core --with-source
flux reconcile kustomization aerial-config --with-source
kubectl get deployments -n default`,
            },
          ],
          checkpoint:
            'Both Flux Kustomizations report `Ready=True`, and `kubectl rollout status` completes without failed pods.',
        },
        {
          id: 'postgres-backups-pitr',
          title: 'CloudNativePG Backups and Recovery',
          lead: 'CloudNativePG manages PostgreSQL 19 backups and point-in-time recovery declaratively.',
          paragraphs: [
            'The `postgres-19` Cluster manifest includes a `ScheduledBackup` resource named `postgres-19-nightly-backup`. Single-node installs suspend this schedule by default.',
            'To enable off-cluster backups, configure `barmanObjectStore` in your private overlay and set `suspend` to `false`. CloudNativePG archives WAL files continuously for point-in-time recovery.',
          ],
          steps: [
            'Configure S3-compatible object storage credentials in Infisical and sync them with External Secrets.',
            'Patch `postgres-19-nightly-backup` to set `spec.suspend: false`.',
            'Run `kubectl get backup,scheduledbackup` to verify completed snapshots.',
          ],
          codeSnippets: [
            {
              language: 'yaml',
              caption: 'Enable nightly CloudNativePG backups in your private overlay',
              code: `apiVersion: postgresql.cnpg.io/v1
kind: ScheduledBackup
metadata:
  name: postgres-19-nightly-backup
  namespace: default
spec:
  suspend: false`,
            },
          ],
          checkpoint:
            '`kubectl get scheduledbackup` shows `postgres-19-nightly-backup` active, and `kubectl get backup` lists completed snapshots.',
          callout: {
            type: 'important',
            title: 'Test Recovery Before an Outage',
            text: 'Restore a backup into a temporary CloudNativePG Cluster periodically to verify your object store credentials and WAL archive.',
          },
        },
        {
          id: 'lkgc-fallback',
          title: 'Last Known Good Configuration (LKGC)',
          lead: 'Services stay online when `config.yaml` contains invalid YAML syntax.',
          paragraphs: [
            'Aerial services reload `config.yaml` dynamically from the read-only `git-sync` mount. If a commit introduces a syntax error, the reloader rejects the broken file.',
            'The service retains its Last Known Good Configuration (LKGC) in memory and continues serving traffic. The ingress service posts a diagnostic alert to the configured system channel.',
          ],
          steps: [
            'Check the system channel alert to identify the exact YAML line and parse error.',
            'Fix the syntax error in your private config repository and push a new commit.',
            'Verify that the service logs a clean configuration reload after `git-sync` pulls the fix.',
          ],
          checkpoint:
            'The service logs a clean `config.yaml` reload with no new parse alerts in `system_channel`.',
          callout: {
            type: 'warning',
            title: 'Cold Restarts Require Valid Config',
            text: 'LKGC protects running pods against bad reloads. A pod that restarts while `config.yaml` is broken cannot load an initial snapshot until you fix the file.',
          },
        },
      ],
      relatedPages: [
        {
          categoryId: 'architecture',
          pageId: 'ci-cd-gitops',
          label: 'Declarative Migrations, CI & GitOps Deploy',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'state-and-durability',
          label: 'PostgreSQL 19 & Restate Durable Execution',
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
      id: 'troubleshooting',
      title: 'Troubleshooting & Recovery',
      summary:
        'Diagnosing failed turns, stalled reconciliations, and service degradations with logs, metrics, and traces.',
      sections: [
        {
          id: 'stalled-flux-reconciliations',
          title: 'Diagnosing Stalled Flux Reconciliations',
          lead: 'Check source sync and Kustomization status first when cluster state lags behind Git.',
          paragraphs: [
            'Flux CD reconciles GitRepository sources and Kustomization manifests on a fixed loop. A YAML error, missing secret, or network failure pauses reconciliation.',
            'Inspect the Flux status conditions to pinpoint whether the failure occurred at Git fetch or manifest apply.',
          ],
          steps: [
            'Run `flux get all -A` to list unhealthy sources and Kustomizations.',
            'Run `flux logs --level=error` to read the exact reconciliation error.',
            'Run `flux reconcile source git <SOURCE_NAME>` for whichever source `flux get all -A` reports as unhealthy.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Inspect Flux health and recent reconciliation errors',
              code: `flux get all -A
flux logs --level=error --since=15m`,
            },
          ],
          checkpoint:
            '`flux get all -A` reports `Ready=True` for the reconciled source and Kustomization.',
        },
        {
          id: 'pod-health-and-events',
          title: 'Checking Pod Health and Cluster Events',
          lead: 'Use Kubernetes pod states and recent events to isolate crashes and scheduling blocks.',
          paragraphs: [
            'Pods in `CrashLoopBackOff`, `ImagePullBackOff`, or `Pending` state surface clear reasons in Kubernetes events. Check events before restarting workloads.',
            'Always inspect the previous container log when a pod restarts repeatedly.',
          ],
          steps: [
            'Run `kubectl get pods -A` to spot pods that are not Ready.',
            'Run `kubectl get events --sort-by=.lastTimestamp -n default` to view recent failures.',
            'Run `kubectl logs <POD_NAME> --previous` to read the crash stack trace.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'List unhealthy or not-Ready pods and recent cluster warning events',
              code: `kubectl get pods -A --field-selector=status.phase!=Running,status.phase!=Succeeded
kubectl get events -n default --field-selector=type=Warning --sort-by=.lastTimestamp`,
            },
          ],
          checkpoint:
            'Unhealthy pods and their root-cause warning events or previous crash logs are identified.',
        },
        {
          id: 'failed-agent-turns',
          title: 'Triaging Failed or Silent Agent Turns',
          lead: 'Follow the request path from gateway ingress through the durable execution engine.',
          paragraphs: [
            'When an agent turn fails, times out, or produces no reply, trace the request across logs and distributed traces. Do not guess from symptoms alone.',
            'Check the Discord gateway service first to confirm message receipt. Then inspect the stateless ingress service and durable execution engine logs for errors.',
          ],
          steps: [
            'Search VictoriaLogs for the channel or thread identifier during the turn window.',
            'Inspect VictoriaTraces to find which span stalled or returned an error status.',
            'Check VictoriaMetrics alerts for Restate workflow retries or NATS consumer lag.',
          ],
          callout: {
            type: 'tip',
            title: 'Check Durable Workflow State',
            text: 'If a turn retries repeatedly, inspect the Restate journal status before restarting the execution engine pod.',
          },
        },
        {
          id: 'database-connectivity',
          title: 'Resolving PostgreSQL Connection Issues',
          lead: 'Verify CloudNativePG primary health, service routing, and role secrets when queries fail.',
          paragraphs: [
            'Most Aerial services connect to the `postgres-19-rw` service with client-certificate TLS. Password-authenticated workloads connect through the `postgres` ClusterIP service.',
            'Connection refusals or TLS errors indicate a primary failover, exhausted connection pool, missing client certificate Secret, or stale `ExternalSecret`.',
          ],
          steps: [
            'Run `kubectl get cluster postgres-19` to confirm `Healthy` status and the current primary pod.',
            'Run `kubectl get secrets -n default` to verify the `postgres-19` CA and client certificate Secrets exist.',
            'Run `kubectl get externalsecret -n default` to verify password-based database secrets show `SecretSynced`.',
            'Check CloudNativePG metrics in Perses for active connection counts and replication lag.',
          ],
          codeSnippets: [
            {
              language: 'bash',
              caption: 'Verify CloudNativePG cluster health, TLS certificate secrets, and synced secrets',
              code: `kubectl get cluster postgres-19 -n default
kubectl get secrets -n default | grep postgres-19
kubectl get externalsecret -n default`,
            },
          ],
          checkpoint:
            '`Cluster/postgres-19` reports `Healthy`, TLS certificate secrets exist, and database `ExternalSecret` objects report `SecretSynced`.',
        },
      ],
      relatedPages: [
        {
          categoryId: 'operations',
          pageId: 'observability',
          label: 'Observability (Metrics, Logs & Traces)',
          relation: 'how-to',
        },
        {
          categoryId: 'architecture',
          pageId: 'event-backbone',
          label: 'NATS JetStream Event Backbone',
          relation: 'explanation',
        },
        {
          categoryId: 'architecture',
          pageId: 'state-and-durability',
          label: 'PostgreSQL 19 & Restate Durable Execution',
          relation: 'explanation',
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
