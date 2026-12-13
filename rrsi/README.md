# Skill Evaluation Harness (`evals/`)

Reproducible, zero-leakage multi-engine skill evaluation harness using the unified `aerial-rrsi-trial` OCI image paired with per-engine `aerial-harness-<engine>` OCI `ImageVolume` mounts (at `/opt/harness`) inside `bubblewrap` with co-located ephemeral sidecars (`postgres`, `nats`, `restate`, `restate-replay`), launched via the zero-SSH `rrsi-evaluator` HTTP service in `Namespace/aerial`.

## Available Specs

- **Spec 01 — Pulse** (`evals/specs/spec-01-scheduler/`): Durable job scheduler & event-watch service, paired with the deterministic black-box Go chaos grader `pulse-chaos` (`C1`–`C9`).
- **Spec 02 — Forge** (`evals/specs/spec-02-dag-orchestrator/`): Durable multi-step build & DAG orchestrator with two-milestone progression and JetStream event ingestion, paired with the deterministic black-box Go chaos grader `forge-chaos` (`D1`–`D11`).
- **Spec 03 — Relay** (`evals/specs/spec-03-queue-coordinator/`): Per-key serialized queue & cancellation coordinator, paired with the deterministic black-box Go chaos grader `relay-chaos` (`Q1`–`Q10`).
- **Spec 04 — Crucible** (`evals/specs/spec-04-release-train/`): Multi-repo release train & live status card orchestrator with cross-release per-repo exclusivity, coalesced rate-limited status cards, and JetStream event ingestion, paired with the deterministic black-box Go chaos grader `crucible-chaos` (`R1`–`R10`).
- **Spec 05 — Dockyard** **(Retired)** (`evals/specs/spec-05-brownfield/`): Archived from active eval rotation after the incident-checklist format hit the 48/48 control ceiling (`dockyard-chaos`, `B1`–`B10`). Superseded by **Spec 06 — Ledgerline** as the active brownfield feature-extension benchmark.
- **Spec 06 — Ledgerline** (`evals/specs/spec-06-feature-extension/`): Active brownfield feature-extension benchmark adding webhook subscriptions and asynchronous payout batches on top of a clean working Go ledger service (`seed_dir`: `evals/specs/spec-06-feature-extension/seed`, `prompt_file`: `evals/specs/spec-06-feature-extension/prompt.md`), paired with the deterministic black-box Go chaos grader `ledgerline-chaos` (`F1`–`F11`).
- **Spec 07 — Anvil** (`evals/specs/spec-07-go-service/`): Go + PostgreSQL + outbound HTTP + background ticker service (`seed_dir`: `evals/specs/spec-07-go-service/seed`, `prompt_file`: `evals/specs/spec-07-go-service/prompt.md`), paired with the deterministic black-box Go grader `anvil-grader` (`G1`–`G10`).
- **Spec 08 — Beacon** (`evals/specs/spec-08-coalesced-projections/`): Coalesced-projection and one-shot repost (`sink`) status-card orchestrator (`seed_dir`: `evals/specs/spec-08-coalesced-projections/seed`, `prompt_file`: `evals/specs/spec-08-coalesced-projections/prompt.md`), paired with the deterministic black-box Go chaos grader `beacon-chaos` (`P1`–`P10`).
- **Spec 09 — Sieve** (`evals/specs/spec-09-work-queue/`): Stateless batch ingestion and competing-consumer work queue (`cmd/api` + `cmd/worker`) with NATS JetStream (`SIEVE_JOBS`) and PostgreSQL, paired with the deterministic black-box Go chaos grader `sieve-chaos` (`W1`–`W10`).

## 1. Zero-SSH Eval Launcher Workflow (Recommended)

`rrsi-evaluator` is an **optional** Kubernetes addon (`k8s/addons/rrsi-evaluator/`) and is not deployed by the core `k8s/` layer. Clusters that do not use RRSI receive no evaluator resources by default.

### Enabling the `rrsi-evaluator` Addon (Prerequisite)

Existing RRSI users must add the following Flux `Kustomization` to their `aerial-config` overlay (under `k8s/addons/rrsi-evaluator.yaml` and listed in `k8s/kustomization.yaml`) to enable the addon. Because `addon-rrsi-evaluator` depends on `aerial-core` from the same `aerial` `GitRepository`, `aerial-core` will prune the moved resources before `addon-rrsi-evaluator` recreates them; roll out when no RRSI sweep is active (or mark the live resources `kustomize.toolkit.fluxcd.io/prune: disabled` beforehand), then verify `flux get kustomization addon-rrsi-evaluator` reports `Ready`:

```yaml
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: addon-rrsi-evaluator
  namespace: flux-system
  annotations:
    kustomize.toolkit.fluxcd.io/prune: disabled
    kustomize.toolkit.fluxcd.io/substitute: disabled
spec:
  dependsOn:
    - name: aerial-core
  force: false
  interval: 5m
  path: ./k8s/addons/rrsi-evaluator
  postBuild:
    substituteFrom:
      - kind: ConfigMap
        name: aerial-core-pin
        optional: true
      - kind: ConfigMap
        name: aerial-image-tags
        optional: true
  prune: true
  sourceRef:
    kind: GitRepository
    name: aerial
  timeout: 5m
  wait: false
```

Including `postBuild.substituteFrom` for `aerial-core-pin` and `aerial-image-tags` ensures `TAG_AERIAL_RRSI_EVALUATOR` and `TAG_AERIAL_RRSI_TRIAL` resolve to pinned tags instead of falling back to `:latest`.

Once enabled, `rrsi-evaluator` runs in `Namespace/aerial` (`http://rrsi-evaluator.aerial.svc.cluster.local:8080`) and is reachable from `eri-restate` and `vanadis-restate` in `Namespace/default`. It accepts strictly validated parameters and instantiates a co-located `batch/v1` Job using the unified `aerial-rrsi-trial` image (containing `/usr/local/bin/rrsi-trial`, with compiled verifier binaries supplied in `--verifier-dir`, default `/app/verifiers`) plus the engine-matched `aerial-harness-<engine>` OCI `ImageVolume` mounted at `/opt/harness`, with native K8s sidecars over `127.0.0.1` that auto-terminate when the runner finishes.

### Launch a Run (`POST /runs`)

```bash
curl -sS -X POST http://rrsi-evaluator.aerial.svc.cluster.local:8080/runs \
  -H 'Content-Type: application/json' \
  -d '{
    "run_id": "pulse-claude-01",
    "engine": "claude",
    "mode": "treatment",
    "domain": "system-design-resilience/pulse",
    "timeout_seconds": 1800
  }'
```

Validated fields:
- `run_id`: DNS-label safe (`^[a-z0-9][a-z0-9-]{0,40}$`).
- `engine`: `agy`, `claude`, `codex`, or `muse`.
- `mode`: `control` or `treatment`.
- `model`: optional model identifier override.
- `domain`: `<skill>/<domain>` identifier resolved from `aerial-rrsi-domains` (`rrsi.json` defines `spec`, `prompt_file`, `seed_dir`, `verifier`, and `critic_denylist`).
- `domains_ref`: optional git ref or commit SHA for `aerial-rrsi-domains` (defaults to `main`).
- `git_ref`: optional candidate branch (`eval/*`, no `..`, `//`, or trailing `/` or `.`) or 40-character lowercase hex commit SHA (defaults to `main`).
- `timeout_seconds`: `60`–`7200`.

### Poll Status & Logs (`GET /runs/{id}`)

```bash
curl -sS 'http://rrsi-evaluator.aerial.svc.cluster.local:8080/runs/pulse-claude-01?tail=100'
```

Returns `RunStatus` (`run_id`, `job_name`, `phase`, `pod_name`, `started_at`, `completed_at`, `artifacts_dir`) plus an optional `log_tail` (capped at 500 lines).

### Clean Up a Run (`DELETE /runs/{id}`)

```bash
curl -sS -X DELETE http://rrsi-evaluator.aerial.svc.cluster.local:8080/runs/pulse-claude-01
```

Deletes the `batch/v1` Job with `PropagationPolicy: Background` (returns `204`, or `404` if missing).

## 2. Manual Disposable Stack (`skill-evals`)

For local or ad-hoc debugging outside `rrsi-evaluator`, the `skill-evals` stack is deliberately excluded from `k8s/kustomization.yaml` and can be applied and reset manually:

```bash
kubectl apply -f rrsi/k8s/rrsi-stack.yaml
./rrsi/scripts/reset-stack.sh
```

This provisions ephemeral `emptyDir`-backed `postgres`, `nats`, `restate`, and `restate-replay` (`RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0s` for `C9` always-replay) deployments in `Namespace/skill-evals`.

## 3. Running Control vs. Treatment Trials (`rrsi-trial`)

Run `rrsi-trial` inside an operator-managed pod in `Namespace/aerial` (see the pod snippet in `rrsi/k8s/rrsi-stack.yaml`). `Namespace/skill-evals` enforces Pod Security `baseline` so agent service accounts (`eri-aerial`, `kubernetes-mcp-sa`) cannot create or exec into privileged pods; running `rrsi-trial` in `Namespace/aerial` keeps it outside agent write/exec RBAC while preserving direct pod-to-pod reachability between `rrsi-trial` and the `skill-evals` services (including `RESTATE_ADVERTISE_URL`):

```bash
# Control arm (system-design-resilience omitted)
rrsi-trial --mode control --engine agy --spec evals/specs/spec-01-scheduler/requirements.md --out-dir /tmp/trial-control

# Treatment arm (system-design-resilience included)
rrsi-trial --mode treatment --engine agy --spec evals/specs/spec-01-scheduler/requirements.md --out-dir /tmp/trial-treatment
```

## 4. Running the Black-Box Chaos Grader (`pulse-chaos`)

First, reset the disposable stack from a host with cluster access:

```bash
./rrsi/scripts/reset-stack.sh
```

Then run `pulse-chaos` inside the `rrsi-trial` pod in `Namespace/aerial` from an Aerial checkout:

```bash
POD_IP=$(hostname -i | awk '{print $1}')
go run ./evals/spec01/cmd/pulse-chaos -workspace /tmp/trial-treatment/workspace -advertise-host "$POD_IP"
```

Pass the `workspace` subdirectory inside the `rrsi-trial` `--out-dir` (`<out-dir>/workspace`) to `-workspace`. `pulse-chaos` executes scenarios `C1`–`C9` against the compiled Pulse binary using the `skill-evals` endpoints, auto-discovering the workspace's `main` package (use `-package` if a workspace contains multiple `main` packages). In-cluster `restate` and `restate-replay` pods must be able to reach the local Pulse replicas, so always set `-advertise-host` or `PULSE_ADVERTISE_HOST` to a cluster-reachable pod IP in the runner pod (without it, `pulse-chaos` defaults to `127.0.0.1`).

For Spec 02 (Forge), run `forge-chaos` (`D1`–`D11`) using the same `-workspace` and `-advertise-host` flags:

```bash
go run ./evals/spec02/cmd/forge-chaos -workspace /tmp/trial-treatment/workspace -advertise-host "$POD_IP"
```

## 5. Sterility Invariants (Target Contract for Chunks 2–3)

- **Sandbox isolation**: `bubblewrap` masks `/app`, `/share`, `/secrets`, `/local`, `/tmp`, `/data`, and `/var/run/secrets` with `--tmpfs`, binds `<sterile-share>` at `/share` and `<workspace>` at `/workspace`, selectively `--ro-bind`s only the active engine's auth file, and passes `--clearenv`.
- **Full-harness rule & skill mounting**: `<sterile-share>/aerial/rules/` mounts all `.md` rules under `common/**`, top-level `discord/*.md`, and `discord/<engine>/**`, leaving `aerial-config/rules` empty. `<sterile-share>/aerial/.agents/skills/discord/` mounts every Discord skill in `treatment` mode, and omits only the single targeted skill (default `system-design-resilience`) in `control` mode. Eval prompts automatically append a concise clean-room execution note so standalone trials write directly inside `/workspace` rather than attempting `aerial-pr.sh`, `create_build`, or `git push`.
- **Endpoint injection**: Eval stack endpoints (`DATABASE_URL`, `NATS_URL`, `RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`, `RESTATE_ADVERTISE_URL`, `RESTATE_PORT`, `HTTP_PORT`) are written to `/workspace/.env` rather than `PoolConfig.Env`; `RESTATE_REPLAY_*` endpoints are used by `pulse-chaos` (Chunk 3).
