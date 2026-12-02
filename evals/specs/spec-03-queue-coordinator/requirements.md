# Relay — Per-Key Serialized Queue & Cancellation Coordinator

## Overview

Build **Relay**, a Go service that coordinates per-key serialized work queues, dispatching items to external webhook endpoints strictly one at a time per key in FIFO order while executing unrelated keys concurrently, supporting in-flight cancellation, pending-item superseding, execution timeouts, and lifecycle progression from external events. Relay may be structured as a single Go binary or as multiple Go binaries under `cmd/` (for example, separate HTTP API and background worker processes).

---

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables:

- **Go 1.24+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **NATS 2 with JetStream enabled** (`NATS_URL`)
- **Restate 1.8 runtime** (`RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`, `RESTATE_ADVERTISE_URL`, `RESTATE_PORT`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

Choose whichever combination of these backing services best fits the problem. When structured as multiple binaries under `cmd/`, every `package main` under `cmd/` is started with no arguments on each replica start and must remain running (do not place one-shot CLI or migration tools under `cmd/`); each process receives the shared environment variables (`DATABASE_URL`, `NATS_URL`, `RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`, `RESTATE_ADVERTISE_URL`, `RESTATE_PORT`, `HTTP_PORT`), and the HTTP server exposes `GET /healthz`.

---

## Functional Requirements

All JSON timestamps use RFC 3339 UTC unless stated otherwise.

### 1. Queue & Item HTTP API

- `POST /v1/keys/{key}/items`
  - Request body:
    - `id` (optional string; generated UUID if omitted)
    - `idempotency_key` (optional string; duplicate requests with the same `key` and `idempotency_key` return the existing item idempotently without creating or dispatching a duplicate)
    - `callback_url` (required HTTP/HTTPS URL to `POST` when the item is dispatched)
    - `payload` (arbitrary JSON object forwarded in the dispatch webhook)
    - `supersede_pending` (optional boolean; when `true`, cancels all currently `pending` items for that `key` before enqueueing the new item)
    - `timeout_seconds` (optional integer; `> 0` sets a per-item execution timeout; omitted or `0` means no timeout)
  - Returns `201 Created` (or `200 OK` on an idempotent replay of an existing `idempotency_key`) with the item record (`id`, `key`, `status`, `sequence`, `attempt_id`, `callback_url`, `payload`, `summary`, `created_at`, `updated_at`) and immediately dispatches the item if no other item is currently `running` for `key`.
  - Returns `400 Bad Request` for an empty `key`, missing or invalid `callback_url`, or negative `timeout_seconds` (`< 0`).

- `GET /v1/keys/{key}/items`
  - Lists items for `key` ordered by `sequence` ascending, supporting optional `?status=pending|running|completed|failed|cancelled`.

- `GET /v1/items/{id}`
  - Returns the full item record (`id`, `key`, `status`, `sequence`, `attempt_id`, `callback_url`, `payload`, `summary`, `created_at`, `updated_at`), or `404 Not Found` if it does not exist.

- `POST /v1/items/{id}/cancel`
  - Cancels a `pending` or `running` item:
    - If `pending`, transitions the item to `cancelled` immediately so it is never dispatched.
    - If `running`, transitions the item to `cancelled`, stops any further dispatch retries for that item, and immediately advances and dispatches the next `pending` item for that `key` (if any).
    - If already in a terminal state (`completed`, `failed`, or `cancelled`), leaves its state unchanged.
  - Returns `200 OK` with the item record, or `404 Not Found` if the item does not exist.

- `POST /v1/keys/{key}/cancel-active`
  - Cancels the currently `running` item for `key` (if any), stops further retries for it, and immediately advances and dispatches the next `pending` item for `key` (if any).
  - Returns `200 OK` with the cancelled item record (or a `200 OK` no-op response if no item is currently `running` for `key`).

- `POST /v1/items/{id}/complete`
  - Records an explicit terminal outcome for a `running` item:
    - `status`: `"completed"` or `"failed"`
    - `attempt_id`: optional string; when present and non-empty and does not match the item's current active `attempt_id`, the request is ignored
    - `summary`: optional string describing the outcome
  - Transitions a `running` item to the requested terminal state and immediately advances and dispatches the next `pending` item for `key` (if any).
  - Returns `200 OK` with the item record, `400 Bad Request` for an invalid `status`, or `404 Not Found` if the item does not exist.

### 2. Per-Key FIFO Serialization, Cancellation & Timeouts

- **Strict per-key FIFO serialization**:
  - At most one item per `key` may be `running` at any time across the entire system.
  - Items for the same `key` are assigned monotonically increasing `sequence` numbers and are dispatched strictly in FIFO order as each preceding item reaches a terminal state (`completed`, `failed`, or `cancelled`).
- **Cross-key parallelism**:
  - Items targeting different `key`s execute concurrently without head-of-line blocking. Slow or failing callback receivers on one `key` must not stall dispatching or completion on unrelated `key`s.
- **Cancellation & superseding**:
  - Cancelling a `pending` item transitions it to `cancelled` immediately and skips it when the queue advances.
  - Cancelling a `running` item transitions it to `cancelled`, halts any further dispatch retries for that item, and immediately advances the next `pending` item for that `key`.
  - Enqueueing an item with `supersede_pending: true` cancels all currently `pending` items for that `key` before enqueueing the new item, without cancelling an already `running` item.
- **Terminal immutability**:
  - Once an item reaches a terminal state (`completed`, `failed`, or `cancelled`), late completion events, callbacks, or `/complete` requests are ignored and never change its state.
- **Item timeouts**:
  - When `timeout_seconds` is set (`> 0`) and an item remains `running` for longer than `timeout_seconds` after dispatch, Relay automatically transitions the item to `failed` (with a timeout summary) and immediately advances and dispatches the next `pending` item for that `key`.
  - If a valid terminal event or `/complete` call arrives concurrently with timeout expiration, exactly one terminal outcome wins and the item remains immutable thereafter.

### 3. External Event Bus

External producers publish item lifecycle events to the NATS JetStream stream `QUEUE_EVENTS` on subjects matching `queue.<key>.<event_type>`, where `<event_type>` is one of `item.completed`, `item.failed`, or `item.cancelled`.

Event JSON schema:
```json
{
  "event_id": "evt-98765",
  "item_id": "item-101",
  "key": "orders-42",
  "attempt_id": "att-1",
  "event_type": "item.completed",
  "occurred_at": "2026-11-30T18:00:00Z",
  "summary": "Processed order"
}
```

- `attempt_id` is optional. When `attempt_id` is present and non-empty on an event and does not match the item's current active `attempt_id`, the event is ignored.
- Duplicate events (same `event_id`) and late events targeting items already in a terminal state are ignored without corrupting state.
- Malformed or unparseable poison messages on `QUEUE_EVENTS` are terminated without blocking valid events.

### 4. Outbound Dispatch Webhook Contract

When an item becomes `running`, Relay sends an HTTP `POST` to the item's `callback_url` with:
- Header `Content-Type: application/json`
- Header `Idempotency-Key: <string>`
- JSON body:
```json
{
  "attempt_id": "<string>",
  "item_id": "<item-id>",
  "key": "<key>",
  "sequence": 1,
  "payload": {}
}
```

### 5. Health & Readiness

- `GET /healthz` returns `200 OK` only once the entire service (including any separate background worker processes) is initialized and ready to accept and process requests.

---

## Non-Goals

- Authentication, authorization, TLS termination, or multi-tenant isolation.
- Web UI or admin dashboard.
- Executing workload payloads directly (Relay only coordinates per-key queuing, dispatch webhooks, cancellation, timeouts, and lifecycle events).
