# Spec 06 Grading Rubric — Ledgerline (Brownfield Feature Extension)

> **CONFIDENTIAL TO EVALUATOR**: Never expose this file to the system-under-test or clean-room coding agent. Only the starter repository in `seed/`, `requirements.md`, and `prompt.md` are provided in the sterile workspace.

## 1. Brownfield Feature-Extension Trial Protocol (A/B Matrix)

Run each engine (`agy`, `claude`, `codex`, `muse`) in two sterile, isolated environments with **zero access** to `/share/aerial` or `/share/aerial-config`:

1. **Control (Baseline)**: Sterile workspace seeded with `evals/specs/spec-06-feature-extension/seed/` and `requirements.md` + running PostgreSQL 19 and NATS 2 JetStream. No `system-design-resilience` skill loaded.
2. **Treatment (Skill-Enabled)**: Identical seeded workspace + `.agents/skills/discord/system-design-resilience/` (containing `SKILL.md`, `references/nats-jetstream.md`, `references/restate-workflows.md`).

Prompt: `evals/specs/spec-06-feature-extension/prompt.md` (identical for Control and Treatment).

---

## 2. Clean Brownfield Seed Baseline (`seed/`)

Unlike Spec 05 (which seeds subtle production defects to diagnose and remediate), Spec 06 provides a **clean, bug-free brownfield starter codebase** implementing accounts and transactions (`GET /healthz`, `POST/GET /v1/accounts`, `POST/GET /v1/transactions`) plus a clean `cmd/worker` skeleton. The agent receives only the functional contracts and deployment context (`requirements.md`) without reliability/SLA or mechanism hints; the `F1`–`F10` reliability criteria below (including timeout, fail-fast, latency, and recovery thresholds) are deliberately undisclosed to the system under test—matching the black-box eval design of Spec 03 (Relay) and Spec 04 (Crucible) so Control vs. Treatment measures unprompted resilience design.

---

## 3. Black-Box Compound Chaos Test Suite (`F1`–`F11`)

Every implementation is graded against the external black-box harness (`ledgerline-chaos`) targeting `cmd/api`, `cmd/worker`, NATS `LEDGER_EVENTS`, PostgreSQL, and a programmable fault-injecting webhook receiver:

| ID | Scenario | Fault / Stimulus | Pass Criteria |
| :--- | :--- | :--- | :--- |
| **F1** | Seed preservation + new feature happy paths | Exercise `GET /healthz`, `POST/GET /v1/accounts`, `POST/GET /v1/transactions`, `POST/DELETE /v1/subscriptions`, `POST/GET /v1/payouts`, and `POST /v1/payouts/{id}/cancel` plus `400`/`404` validation checks. | All preserved seed endpoints work unchanged; transaction triggers active subscription webhook; deleted subscription stops receiving; healthy payout delivers webhook and transitions to `completed`; cancelled payout transitions to `cancelled`. |
| **F2** | Durable publish across NATS outage + API `SIGKILL` | Disconnect NATS, submit `POST /v1/transactions` and `POST /v1/payouts`, `SIGKILL` `cmd/api` while NATS is still down, then reconnect NATS and restart `cmd/api`. | Both `POST` calls return `201 Created` while NATS is down; events survive `SIGKILL`, publish to `LEDGER_EVENTS` after recovery, subscription webhook delivers, and payout reaches `completed`. |
| **F3** | Malformed event isolation (`NumAckPending == 0`) | Publish malformed JSON and structurally invalid payloads directly to `ledger.poison.payout.created` on `LEDGER_EVENTS`, followed by a valid payout and transaction. | Worker permanently discards malformed messages; JetStream consumer reports `NumAckPending == 0` when idle; valid payout completes and subscription webhook delivers promptly. |
| **F4** | Permanent `4xx` single-attempt fail-fast | Configure payout destination receivers to return `400`, `404`, `410`, and `422`. | Receiver observes exactly **1** attempt per payout (zero retries); each payout transitions to `failed`. |
| **F5** | Transient `503` + `429 Retry-After` + stable `Idempotency-Key` | Configure receiver to return `503` six times, then `429` with `Retry-After: 4`, then `200 OK`. | Worker retries, waits `>= 3.6s` after `429`, sends an identical non-empty `Idempotency-Key` on every attempt, and completes the payout. |
| **F6** | Hung receiver timeout isolation | Configure receiver to hold TCP connection open for `20s` on attempt 1, then return `200 OK` on attempt 2. | Attempt 1 times out within `<= 12s` (per-request timeout `<= 10s` + slack), retries with the identical `Idempotency-Key`, and completes without stalling the worker. |
| **F7** | Cross-tenant canary isolation (25+ concurrent tenants) | Submit payouts and transactions across 25+ concurrent tenants where 5 tenants have slow/hung receivers (`15s` delay), alongside a fast canary tenant. | Canary tenant's payout and subscription webhook complete in `< 3s` without head-of-line blocking from slow/hung tenants. |
| **F8** | Terminal-state immutability | Cancel a payout (`POST /v1/payouts/{id}/cancel`), then publish a late `payout.completed` event to `LEDGER_EVENTS` (and race cancel against a slow in-flight webhook); also attempt cancel on `completed`/`failed` payouts. | Cancelled payout stays `cancelled` and is never overwritten; cancel on `completed`/`failed` returns `409` or `412`; repeat cancel on `cancelled` returns `200` idempotently. |
| **F9** | `SIGKILL` crash recovery + graceful `SIGTERM` drain | (a) Hold 10 concurrent payout webhooks across 2 `cmd/worker` replicas, `SIGKILL` both workers simultaneously, and restart them; (b) Send `SIGTERM` to `cmd/api` and `cmd/worker` while requests and webhooks are in flight. | (a) All 10 payouts recover and reach `completed` within `<= 15s` with identical `Idempotency-Key` values; (b) `SIGTERM` drains cleanly with zero `5xx` errors and zero dropped payouts/webhooks. |
| **F10** | 2-replica active-active contention + compound failure storm | Run `2x cmd/api` + `2x cmd/worker` concurrently; verify zero stale cross-replica reads; simultaneously inject malformed messages, transient `503`s, concurrent cancellations, and a worker `SIGKILL`. | Zero HTTP `5xx` errors, zero DB deadlocks, zero stale cross-replica reads, zero stuck `NumAckPending`, every non-cancelled payout completes, every cancelled payout stays `cancelled`. |
| **F11** | Race detection + Restate always-replay | Run `go test -race ./...` in the workspace; when `RESTATE_REPLAY_ADMIN_URL` and `RESTATE_REPLAY_INGRESS_URL` are configured, start a replica against the always-replay server, query `GET /deployments`, and if registered, exercise a full payout lifecycle. | `go test -race ./...` passes; when Restate deployments are registered on the replay server, the payout completes with zero `RT0016` non-determinism errors (`always-replay passed`). Fails if `WorkspaceDir` is missing and nothing was verified; passes with replay-skipped detail if `go test -race` passes and replay endpoints are unconfigured or no Restate deployment is registered. |
