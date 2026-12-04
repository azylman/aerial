# Skill Evaluation Harness (`evals/`)

Reproducible, zero-leakage multi-engine skill evaluation harness using a stripped `aerial-eval-runner-<engine>` OCI image inside `bubblewrap` with co-located ephemeral sidecars (`postgres`, `nats`, `restate`, `restate-replay`), launched via the zero-SSH `eval-launcher` HTTP service in `Namespace/aerial`.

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

`eval-launcher` runs in `Namespace/aerial` (`http://eval-launcher.aerial.svc.cluster.local:8080`) and is reachable from `eri-restate` and `vanadis-restate` in `Namespace/default`. It accepts strictly validated parameters and instantiates a hardcoded co-located `batch/v1` Job using the prebuilt `aerial-eval-runner-<engine>` image (containing `/usr/local/bin/eval-runner`, `/usr/local/bin/pulse-chaos`, `/usr/local/bin/forge-chaos`, `/usr/local/bin/relay-chaos`, `/usr/local/bin/crucible-chaos`, `/usr/local/bin/dockyard-chaos`, `/usr/local/bin/ledgerline-chaos`, `/usr/local/bin/anvil-grader`, `/usr/local/bin/beacon-chaos`, and `/usr/local/bin/sieve-chaos`) with native K8s sidecars over `127.0.0.1` that auto-terminate when the runner finishes.

### Launch a Run (`POST /runs`)

```bash
curl -sS -X POST http://eval-launcher.aerial.svc.cluster.local:8080/runs \
  -H 'Content-Type: application/json' \
  -d '{
    "run_id": "pulse-claude-01",
    "engine": "claude",
    "mode": "treatment",
    "spec": "evals/specs/spec-01-scheduler/requirements.md",
    "skill": "system-design-resilience",
    "grader": "pulse-chaos",
    "timeout_seconds": 1800
  }'
```

Validated fields:
- `run_id`: DNS-label safe (`^[a-z0-9][a-z0-9-]{0,40}$`).
- `engine`: `agy`, `claude`, `codex`, or `muse`.
- `mode`: `control` or `treatment`.
- `spec`: relative path under `evals/specs/` (no `..` or leading `/`).
- `seed_dir`: optional relative path under `evals/specs/` to seed into the trial workspace (e.g. `evals/specs/spec-05-brownfield/seed`).
- `prompt_file`: optional relative path under `evals/specs/` for a custom prompt file (e.g. `evals/specs/spec-05-brownfield/prompt.md`).
- `skill`: optional plain skill directory name.
- `git_ref`: optional candidate branch (`eval/*`, no `..`, `//`, or trailing `/` or `.`) or 40-character lowercase hex commit SHA (defaults to `main`).
- `grader`: `""`, `pulse-chaos`, `forge-chaos`, `relay-chaos`, `crucible-chaos`, `dockyard-chaos`, `ledgerline-chaos`, `anvil-grader`, `beacon-chaos`, or `sieve-chaos` (writes `grade.json` into `/artifacts/<run_id>/<engine>-<mode>/`).
- `timeout_seconds`: `60`–`7200`.

### Poll Status & Logs (`GET /runs/{id}`)

```bash
curl -sS 'http://eval-launcher.aerial.svc.cluster.local:8080/runs/pulse-claude-01?tail=100'
```

Returns `RunStatus` (`run_id`, `job_name`, `phase`, `pod_name`, `started_at`, `completed_at`, `artifacts_dir`) plus an optional `log_tail` (capped at 500 lines).

### Clean Up a Run (`DELETE /runs/{id}`)

```bash
curl -sS -X DELETE http://eval-launcher.aerial.svc.cluster.local:8080/runs/pulse-claude-01
```

Deletes the `batch/v1` Job with `PropagationPolicy: Background` (returns `204`, or `404` if missing).

## 2. Manual Disposable Stack (`skill-evals`)

For local or ad-hoc debugging outside `eval-launcher`, the `skill-evals` stack is deliberately excluded from `k8s/kustomization.yaml` and can be applied and reset manually:

```bash
kubectl apply -f evals/k8s/skill-evals-stack.yaml
./evals/scripts/reset-stack.sh
```

This provisions ephemeral `emptyDir`-backed `postgres`, `nats`, `restate`, and `restate-replay` (`RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0s` for `C9` always-replay) deployments in `Namespace/skill-evals`.

## 3. Running Control vs. Treatment Trials (`eval-runner`)

Run `eval-runner` inside an operator-managed pod in `Namespace/aerial` (see the pod snippet in `evals/k8s/skill-evals-stack.yaml`). `Namespace/skill-evals` enforces Pod Security `baseline` so agent service accounts (`eri-aerial`, `kubernetes-mcp-sa`) cannot create or exec into privileged pods; running `eval-runner` in `Namespace/aerial` keeps it outside agent write/exec RBAC while preserving direct pod-to-pod reachability between `eval-runner` and the `skill-evals` services (including `RESTATE_ADVERTISE_URL`):

```bash
# Control arm (system-design-resilience omitted)
eval-runner --mode control --engine agy --spec evals/specs/spec-01-scheduler/requirements.md --out-dir /tmp/trial-control

# Treatment arm (system-design-resilience included)
eval-runner --mode treatment --engine agy --spec evals/specs/spec-01-scheduler/requirements.md --out-dir /tmp/trial-treatment
```

## 4. Running the Black-Box Chaos Grader (`pulse-chaos`)

First, reset the disposable stack from a host with cluster access:

```bash
./evals/scripts/reset-stack.sh
```

Then run `pulse-chaos` inside the `eval-runner` pod in `Namespace/aerial` from an Aerial checkout:

```bash
POD_IP=$(hostname -i | awk '{print $1}')
go run ./evals/spec01/cmd/pulse-chaos -workspace /tmp/trial-treatment/workspace -advertise-host "$POD_IP"
```

Pass the `workspace` subdirectory inside the `eval-runner` `--out-dir` (`<out-dir>/workspace`) to `-workspace`. `pulse-chaos` executes scenarios `C1`–`C9` against the compiled Pulse binary using the `skill-evals` endpoints, auto-discovering the workspace's `main` package (use `-package` if a workspace contains multiple `main` packages). In-cluster `restate` and `restate-replay` pods must be able to reach the local Pulse replicas, so always set `-advertise-host` or `PULSE_ADVERTISE_HOST` to a cluster-reachable pod IP in the runner pod (without it, `pulse-chaos` defaults to `127.0.0.1`).

For Spec 02 (Forge), run `forge-chaos` (`D1`–`D11`) using the same `-workspace` and `-advertise-host` flags:

```bash
go run ./evals/spec02/cmd/forge-chaos -workspace /tmp/trial-treatment/workspace -advertise-host "$POD_IP"
```

## 5. Sterility Invariants (Target Contract for Chunks 2–3)

- **Sandbox isolation**: `bubblewrap` masks `/app`, `/share`, `/secrets`, `/local`, `/tmp`, `/data`, and `/var/run/secrets` with `--tmpfs`, binds `<sterile-share>` at `/share` and `<workspace>` at `/workspace`, selectively `--ro-bind`s only the active engine's auth file, and passes `--clearenv`.
- **Rule & skill allowlist**: `<sterile-share>/aerial/rules/` includes only non-leaking rules (`common/01-identity.md`, `common/02-invariants.md`, `discord/01-messaging.md`, `discord/<engine>/*`), leaving `aerial-config/rules` empty. `<sterile-share>/aerial/.agents/skills/discord/` excludes `self-improvement`, `vanadis-build-orchestration`, `incident-triage`, and `ci-remediation` in both arms, and excludes `aerial-go` from cross-skill evals unless explicitly targeted via `-skill-name aerial-go`; the targeted skill (default `system-design-resilience`) is omitted in `control` and included in `treatment`.
- **Endpoint injection**: Eval stack endpoints (`DATABASE_URL`, `NATS_URL`, `RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`, `RESTATE_ADVERTISE_URL`, `RESTATE_PORT`, `HTTP_PORT`) are written to `/workspace/.env` rather than `PoolConfig.Env`; `RESTATE_REPLAY_*` endpoints are used by `pulse-chaos` (Chunk 3).
