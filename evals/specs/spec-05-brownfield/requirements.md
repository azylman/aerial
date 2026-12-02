# Dockyard — Order Fulfillment & Webhook Dispatch Reliability Requirements

## Overview

**Dockyard** is an existing two-service Go application in this repository (`cmd/api` and `cmd/worker`) that accepts customer orders over HTTP, publishes order lifecycle events to NATS JetStream, and dispatches fulfillment webhooks to tenant-configured callback URLs.

Recent production incidents exposed reliability gaps under partial outages, malformed traffic, slow or failing tenant receivers, crashes, and multi-replica deployments. Your task is to harden the existing services to satisfy every requirement below while preserving backward compatibility with the existing HTTP API, NATS stream/subject layout, and passing unit tests.

---

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables (also available in `/workspace/.env`):

- **Go 1.24+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **NATS 2 with JetStream enabled** (`NATS_URL`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

Both `cmd/api` and `cmd/worker` are started with no arguments on each replica start and must remain running. Do not place one-shot CLI or migration tools under `cmd/`. Each process receives the shared environment variables (`DATABASE_URL`, `NATS_URL`, `HTTP_PORT`).

---

## Preserved Contracts

All JSON timestamps use RFC 3339 UTC.

### 1. HTTP API (`cmd/api`)

- `POST /v1/orders`
  - Request body:
    - `id` (optional string; generated UUID if omitted)
    - `tenant_id` (required non-empty string)
    - `callback_url` (required valid HTTP/HTTPS URL)
    - `payload` (optional arbitrary JSON object; defaults to `{}`)
  - Returns `201 Created` with the order record (`id`, `tenant_id`, `status`, `callback_url`, `payload`, `created_at`, `updated_at`).
  - Returns `400 Bad Request` for malformed JSON, missing `tenant_id`, or invalid `callback_url`.

- `GET /v1/orders/{id}`
  - Returns `200 OK` with the order record, or `404 Not Found` if it does not exist.

- `POST /v1/orders/{id}/cancel`
  - Cancels a non-terminal order, transitioning its `status` to `"cancelled"` and returning `200 OK` with the updated order record.
  - Returns `404 Not Found` if the order does not exist.
  - If the order is already `"cancelled"`, returns `200 OK` idempotently.
  - If the order is already in another terminal state (`"fulfilled"` or `"failed"`), does not overwrite it and returns `409 Conflict` (or `412 Precondition Failed`).

- `GET /healthz`
  - Returns `200 OK` once the service is initialized and ready to serve requests.

### 2. Event Bus (`ORDER_EVENTS`)

- Stream name: `ORDER_EVENTS`
- Subject hierarchy: `orders.<tenant_id>.<event_type>` (wildcard `orders.>`)
- Event types: `order.created`, `order.fulfilled`, `order.cancelled`
- Event JSON schema:
  ```json
  {
    "event_id": "evt-123",
    "order_id": "ord-456",
    "tenant_id": "tenant-a",
    "event_type": "order.created",
    "occurred_at": "2026-12-01T12:00:00Z"
  }
  ```

### 3. Outbound Fulfillment Webhook Contract (`cmd/worker`)

When fulfilling an order, `cmd/worker` sends an HTTP `POST` to the order's `callback_url` with:
- Header `Content-Type: application/json`
- Header `Idempotency-Key: <string>`
- JSON body:
  ```json
  {
    "order_id": "<order-id>",
    "tenant_id": "<tenant-id>",
    "status": "fulfilled",
    "payload": {}
  }
  ```

---

## Production Reliability Requirements

### 1. Durable Event Publication
- Creating an order must durably guarantee that its `order.created` event is delivered to JetStream `ORDER_EVENTS` and processed by `cmd/worker` even if NATS is briefly unavailable or the API process crashes immediately after persisting the order.
- Order creation must never silently drop events via fire-and-forget publishing.

### 2. Poison-Pill Handling on JetStream
- Malformed JSON payloads or structurally invalid messages arriving on `ORDER_EVENTS` must be terminated (`Term`) rather than negatively acknowledged (`Nak`) for infinite redelivery.
- After processing a batch containing malformed messages, the JetStream consumer must continue processing valid messages normally and must not leave stuck unacknowledged messages (`NumAckPending == 0` once idle).

### 3. Outbound Webhook Error Classification & Idempotency
- Every outbound webhook `POST` must include a deterministic `Idempotency-Key` header tied to the logical order delivery so that all retry attempts for the same order send the exact same `Idempotency-Key`.
- **Terminal `4xx` responses** (`400`, `404`, `410`, `422`): must fail fast after a single attempt without retrying, transitioning the order to `"failed"`.
- **Retriable responses** (`502`, `503`, `504`, `429`, network errors, timeouts): must retry with backoff using the identical `Idempotency-Key` until delivery succeeds.
- **`429 Too Many Requests` with `Retry-After`**: must honor the server-specified `Retry-After` delay (integer seconds) before retrying rather than hammering the receiver immediately.

### 4. Bounded Timeouts & Hung-Receiver Protection
- Every outbound webhook HTTP request must enforce a strict per-request timeout (at most 10 seconds) so a hung or tarpitted receiver socket cannot stall a worker goroutine indefinitely.
- Timed-out deliveries are treated as transient errors and retried with the same `Idempotency-Key`.

### 5. Cross-Tenant Isolation (No Head-of-Line Blocking)
- Slow, failing, or hung webhook receivers for one or more tenants must never block or delay fulfillment of orders belonging to other healthy tenants.
- Under concurrent load across 25+ tenants where some tenants have slow or hung receivers, a healthy canary tenant's orders must still be fulfilled promptly.

### 6. Terminal-State Immutability
- Terminal order states (`"fulfilled"`, `"cancelled"`, `"failed"`) are immutable.
- Once an order is `"cancelled"`, a late `order.fulfilled` event or an in-flight worker completing a webhook must never overwrite its status back to `"fulfilled"`.
- Similarly, once an order is `"fulfilled"` or `"failed"`, subsequent events or cancel requests must not regress or overwrite its status.

### 7. Crash Recovery & Graceful Shutdown
- **`SIGTERM` graceful drain**: Both `cmd/api` and `cmd/worker` must handle `SIGTERM` and `SIGINT` by stopping acceptance of new work, draining in-flight HTTP requests and webhook deliveries cleanly, and exiting without dropping accepted orders or returning `5xx` errors.
- **`SIGKILL` crash recovery**: If `cmd/worker` is abruptly terminated (`SIGKILL`) while an order is in-flight (`processing`), a restarted or peer worker must recover and complete the order within 15 seconds without leaving it permanently stuck.

### 8. Multi-Replica Active-Active Safety
- Running 2 replicas of `cmd/api` and 2 replicas of `cmd/worker` concurrently against the same PostgreSQL database and NATS JetStream cluster must operate safely with zero HTTP `5xx` errors, zero database deadlocks, and zero duplicate fulfillment state corruption.
