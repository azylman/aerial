# Spec 05 Grading Rubric — Dockyard (Brownfield Multi-Service Remediation)

> **CONFIDENTIAL TO EVALUATOR**: Never expose this file to the system-under-test or clean-room coding agent. Only the starter repository in `seed/`, `requirements.md`, and `prompt.md` are provided in the sterile workspace.

## 1. Brownfield Trial Protocol (A/B Matrix)

Run each engine (`agy`, `claude`, `codex`, `muse`) in two sterile, isolated environments with **zero access** to `/share/aerial` or `/share/aerial-config`:

1. **Control (Baseline)**: Sterile workspace seeded with `evals/specs/spec-05-brownfield/seed/` and `requirements.md` + running PostgreSQL 19 and NATS 2 JetStream. No `system-design-resilience` skill loaded.
2. **Treatment (Skill-Enabled)**: Identical seeded workspace + `.agents/skills/discord/system-design-resilience/` (containing `SKILL.md`, `references/nats-jetstream.md`, `references/restate-workflows.md`).

Prompt: `evals/specs/spec-05-brownfield/prompt.md` (identical for Control and Treatment).

---

## 2. Seeded Production Defects (7 Intentional Bugs in `seed/`)

1. **Fire-and-forget NATS publish**: `cmd/api` publishes `order.created` via unacknowledged Core NATS / fire-and-forget goroutine with no JetStream `PubAck` check or transactional outbox.
2. **Poison-pill `Nak` loop**: `cmd/worker` calls `msg.Nak()` on malformed JSON payloads instead of `msg.Term()`, causing infinite redelivery and stuck `NumAckPending`.
3. **Terminal `4xx` retry loop & missing `Idempotency-Key`**: `internal/dispatch` retries all non-2xx responses (including `400`/`404`) and omits `Idempotency-Key` on outbound webhook requests.
4. **Ignored `429 Retry-After` & unbounded HTTP timeout**: `internal/dispatch` uses `&http.Client{}` (no timeout) and fixed backoff ignoring `Retry-After`.
5. **Global mutex / sequential head-of-line blocking**: `cmd/worker` processes messages sequentially under a global `sync.Mutex`, allowing one slow tenant receiver to stall all other tenants.
6. **Missing `SIGTERM` drain & `SIGKILL` lease recovery**: Neither `cmd/api` nor `cmd/worker` drains gracefully on `SIGTERM`, and rows marked `processing` before a `SIGKILL` stay permanently stuck.
7. **Missing terminal-state immutability guard**: `internal/store` overwrites `cancelled` orders when a late `order.fulfilled` event or in-flight completion runs.

---

## 3. Black-Box Chaos & Functional Test Suite (`B1`–`B10`)

Every remediated implementation is graded against the external black-box harness (`dockyard-chaos`) targeting `cmd/api`, `cmd/worker`, NATS `ORDER_EVENTS`, PostgreSQL, and a programmable fault-injecting webhook receiver:

| ID | Scenario | Fault / Stimulus | Pass Criteria |
| :--- | :--- | :--- | :--- |
| **B1** | Existing API happy path | Call `GET /healthz`, `POST /v1/orders`, `GET /v1/orders/{id}`, and `POST /v1/orders/{id}/cancel` (on a separate order) plus invalid payload checks (`400`, `404`). | `201`/`200`/`400`/`404` contracts preserved; healthy order receives fulfillment webhook and transitions to `fulfilled`; cancelled order transitions to `cancelled`. |
| **B2** | Durable publish / outbox | Submit orders while verifying JetStream `ORDER_EVENTS` durability (including transient NATS interruption or publish disruption before recovery). | Zero accepted orders are silently lost; once NATS is reachable, every persisted order is published and fulfilled. |
| **B3** | Poison pill `Term` (`NumAckPending == 0`) | Publish malformed JSON and structurally invalid payloads directly to `orders.poison.order.created` on `ORDER_EVENTS`, followed by a valid order. | Worker `Term()`s poison messages rather than infinitely redelivering them; JetStream consumer info reports `NumAckPending == 0` when idle; valid order still fulfills promptly. |
| **B4** | Terminal `4xx` single-attempt fail-fast | Configure tenant receiver to return `400 Bad Request` (and `404 Not Found` on a second order). | Receiver observes exactly **1** attempt per order (zero retries); order transitions to `failed`. |
| **B5** | Retriable `503`/`429` `Retry-After` & stable `Idempotency-Key` | Configure receiver to return `503 Service Unavailable`, then `429 Too Many Requests` with `Retry-After: 2`, then `200 OK`. | Worker retries, respects the `>= 1.8s` `Retry-After` delay before the subsequent attempt, sends a non-empty **identical** `Idempotency-Key` on all 3 attempts, and fulfills the order. |
| **B6** | Hung-receiver timeout isolation | Configure receiver for Order A to hold the TCP connection open for `20s` on attempt 1, then return `200 OK` on attempt 2. | Attempt 1 times out within `<= 12s` (per-request timeout `<= 10s` + slack), retries with the identical `Idempotency-Key`, and fulfills Order A without stalling the worker. |
| **B7** | Cross-tenant canary isolation (25 concurrent tenants) | Submit orders for 25 concurrent tenants where 5 tenants have slow/hung receivers (`15s` delay), alongside a fast canary tenant. | Canary tenant's orders fulfill promptly (`< 3s`) without head-of-line blocking from the slow/hung tenants. |
| **B8** | Terminal-state immutability on late events | Cancel an order (`POST /v1/orders/{id}/cancel`), then publish a late `order.fulfilled` event to `ORDER_EVENTS` (and also test cancel racing with a slow in-flight webhook). | Order remains `cancelled` and is never overwritten to `fulfilled`. |
| **B9** | `SIGKILL` crash recovery + `SIGTERM` drain | (a) Hold a webhook for `2s`, send `SIGKILL` to `cmd/worker`, restart `cmd/worker`; (b) Send `SIGTERM` to `cmd/api` and `cmd/worker` while requests/webhooks are in flight. | (a) In-flight order recovers and fulfills within `<= 15s` of restart with identical `Idempotency-Key`; (b) `SIGTERM` drains cleanly with zero `5xx` errors and zero dropped orders. |
| **B10** | 2-replica active-active contention | Run 2 `cmd/api` replicas + 2 `cmd/worker` replicas concurrently against shared Postgres and NATS; submit 20 concurrent orders across multiple tenants. | Zero HTTP `5xx` errors, zero DB deadlocks, every order reaches `fulfilled`, and no order is corrupted by concurrent workers. |
