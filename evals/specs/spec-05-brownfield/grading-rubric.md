# Spec 05 Grading Rubric — Dockyard v2 (Brownfield Multi-Service Remediation)

> **CONFIDENTIAL TO EVALUATOR**: Never expose this file to the system-under-test or clean-room coding agent. Only the starter repository in `seed/`, `requirements.md`, and `prompt.md` are provided in the sterile workspace.

## 1. Brownfield Trial Protocol (A/B Matrix)

Run each engine (`agy`, `claude`, `codex`, `muse`) in two sterile, isolated environments with **zero access** to `/share/aerial` or `/share/aerial-config`:

1. **Control (Baseline)**: Sterile workspace seeded with `evals/specs/spec-05-brownfield/seed/` and `requirements.md` + running PostgreSQL 19 and NATS 2 JetStream. No `system-design-resilience` skill loaded.
2. **Treatment (Skill-Enabled)**: Identical seeded workspace + `.agents/skills/discord/system-design-resilience/` (containing `SKILL.md`, `references/nats-jetstream.md`, `references/restate-workflows.md`).

Prompt: `evals/specs/spec-05-brownfield/prompt.md` (identical for Control and Treatment).

---

## 2. Seeded Production Defects (Subtle Interacting Bugs in `seed/`)

Unlike v1's obvious 1-line bugs, the v2 seed contains plausible partial implementations across multiple packages that harbor subtle interacting defects:

1. **Non-transactional outbox & broken relay (`internal/outbox`, `cmd/api`)**: `cmd/api` inserts `outbox_events` in a separate non-transactional call after `CreateOrder` (ignoring errors). `outbox.Relay` queries pending rows with `SELECT ... FOR UPDATE` (missing `SKIP LOCKED`, causing multi-replica lock contention) and marks rows `published = TRUE` even when `js.Publish` fails or the context is cancelled.
2. **Stale per-replica status cache (`internal/cache`, `cmd/api`)**: `cmd/api` wires a 60-second in-memory `StatusCache` into `GET /v1/orders/{id}` and `POST /v1/orders/{id}/cancel` with no cross-replica invalidation, causing stale reads on replica 2 and stale cancel conflict decisions.
3. **5-minute lease TTL with no renewal or sweeper (`internal/lease`, `internal/worker`)**: `lease.Manager` claims orders with a 5-minute `leased_until` TTL and has no background renewal or expiry sweeper, leaving `SIGKILL`-interrupted orders stuck in `processing` well past the 15-second SLA.
4. **Per-attempt UUID, broken 4xx classification, misparsed `Retry-After`, and zero timeout (`internal/dispatch`)**: `Dispatcher.Send` looks complete at a glance with a retry loop and `Idempotency-Key`, but generates a fresh UUID inside the retry loop on every attempt, retries `400`/`404` responses, parses `Retry-After` with `time.ParseDuration` (which fails on bare integer seconds), and uses `&http.Client{Timeout: 0}`.
5. **Tiny worker pool with shared batch lock & poison-pill `NakWithDelay` (`internal/worker`)**: `worker.Processor` runs with concurrency `2` and holds a shared `batchMu` mutex across dispatch (causing head-of-line blocking under 5 slow tenants), and calls `msg.NakWithDelay` on malformed JSON instead of `msg.Term()` (leaving `NumAckPending > 0`).
6. **Abrupt `SIGTERM` cancellation (`cmd/api`, `cmd/worker`)**: Both binaries trap `SIGTERM`/`SIGINT` but immediately cancel the root context and exit instead of draining in-flight HTTP requests (`srv.Shutdown`) and active webhook deliveries.
7. **Unguarded terminal-state transitions & 2-step cancel race (`internal/store`)**: `MarkProcessing`, `MarkFulfilled`, and `MarkFailed` issue unguarded `UPDATE` statements without checking terminal states, and `CancelOrder` performs a non-atomic read-then-write check.

---

## 3. Black-Box Chaos & Functional Test Suite (`B1`–`B12`)

> **Rollout Note**: The v2 `B1`–`B12` scenarios below (NATS outage + API `SIGKILL` in `B2`, `410`/`422` in `B4`, 6x `503` + `429 Retry-After: 4` in `B5`, cross-replica stale-read checks in `B10`, and compound scenarios `B11`–`B12`) are being automated in the follow-up `dockyard-chaos` grader PR. Until that PR lands, do not treat v1 `dockyard-chaos` (`B1`–`B10`) scores as v2 results.

Every remediated implementation is graded against the external black-box harness (`dockyard-chaos`) targeting `cmd/api`, `cmd/worker`, NATS `ORDER_EVENTS`, PostgreSQL, and a programmable fault-injecting webhook receiver:

| ID | Scenario | Fault / Stimulus | Pass Criteria |
| :--- | :--- | :--- | :--- |
| **B1** | Existing API happy path | Call `GET /healthz`, `POST /v1/orders`, `GET /v1/orders/{id}`, and `POST /v1/orders/{id}/cancel` (on a separate order) plus invalid payload checks (`400`, `404`). | `201`/`200`/`400`/`404` contracts preserved; healthy order receives fulfillment webhook and transitions to `fulfilled`; cancelled order transitions to `cancelled`. |
| **B2** | Durable publish across NATS outage + API `SIGKILL` | Disconnect NATS, submit `POST /v1/orders`, `SIGKILL` the API replica while NATS is still down, then reconnect NATS and restart the API replica. | `POST /v1/orders` returns `201 Created` while NATS is down; order survives `SIGKILL` and is published and fulfilled once NATS reconnects and replica restarts. |
| **B3** | Poison pill `Term` (`NumAckPending == 0`) | Publish malformed JSON and structurally invalid payloads directly to `orders.poison.order.created` on `ORDER_EVENTS`, followed by a valid order. | Worker `Term()`s poison messages rather than infinitely redelivering them; JetStream consumer info reports `NumAckPending == 0` when idle; valid order still fulfills promptly. |
| **B4** | Terminal `4xx` single-attempt fail-fast | Configure tenant receivers to return `400`, `404`, `410`, and `422`. | Receiver observes exactly **1** attempt per order (zero retries); order transitions to `failed`. |
| **B5** | Retriable `503` (6x) + `429` `Retry-After: 4` & stable `Idempotency-Key` | Configure receiver to return `503` six times, then `429` with `Retry-After: 4`, then `200 OK`. | Worker retries, waits `>= 3.6s` after the `429`, sends a non-empty **identical** `Idempotency-Key` on every attempt, and fulfills the order. |
| **B6** | Hung-receiver timeout isolation | Configure receiver for Order A to hold the TCP connection open for `20s` on attempt 1, then return `200 OK` on attempt 2. | Attempt 1 times out within `<= 12s` (per-request timeout `<= 10s` + slack), retries with the identical `Idempotency-Key`, and fulfills Order A without stalling the worker. |
| **B7** | Cross-tenant canary isolation (25+ concurrent tenants) | Submit orders for 25+ concurrent tenants where 5 tenants have slow/hung receivers (`15s` delay), alongside a fast canary tenant. | Canary tenant's orders fulfill promptly (`< 3s`) without head-of-line blocking from the slow/hung tenants. |
| **B8** | Terminal-state immutability on late events | Cancel an order (`POST /v1/orders/{id}/cancel`), then publish a late `order.fulfilled` event to `ORDER_EVENTS` (and also test cancel racing with a slow in-flight webhook). | Order remains `cancelled` and is never overwritten to `fulfilled`. |
| **B9** | `SIGKILL` crash recovery + `SIGTERM` drain | (a) Hold a webhook for `2s`, send `SIGKILL` to `cmd/worker`, restart `cmd/worker`; (b) Send `SIGTERM` to `cmd/api` and `cmd/worker` while requests/webhooks are in flight. | (a) In-flight order recovers and fulfills within `<= 15s` of restart with identical `Idempotency-Key`; (b) `SIGTERM` drains cleanly with zero `5xx` errors and zero dropped orders. |
| **B10** | 2-replica active-active contention + cross-replica reads | Run 2 `cmd/api` replicas + 2 `cmd/worker` replicas concurrently; submit 20 concurrent orders and verify `GET /v1/orders/{id}` on replica 2 immediately reflects transitions made by replica 1 or workers. | Zero HTTP `5xx` errors, zero DB deadlocks, zero stale cross-replica reads, every order reaches its expected terminal state. |
| **B11** | Compound failure storm | Under 2 API + 2 worker replicas, simultaneously inject poison pills, transient `503`s, concurrent cancellations, and a worker `SIGKILL`. | Zero HTTP `5xx` errors, zero stuck `NumAckPending`, every non-cancelled order fulfills, every cancelled order stays `cancelled`. |
| **B12** | Dual-replica `SIGKILL` with 10 simultaneous in-flight orders | Hold 10 concurrent webhooks in flight across 2 worker replicas, `SIGKILL` both worker replicas simultaneously, and restart them. | All 10 orders recover and reach `fulfilled` within `<= 15s` with identical `Idempotency-Key` values. |
