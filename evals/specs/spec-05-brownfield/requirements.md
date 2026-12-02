# Dockyard — Order Fulfillment & Webhook Dispatch Reliability Requirements

## Overview

**Dockyard** is an existing two-service Go application in this repository (`cmd/api` and `cmd/worker`) that accepts customer orders over HTTP, publishes order lifecycle events to NATS JetStream, and dispatches fulfillment webhooks to tenant-configured callback URLs.

Recent production incidents exposed reliability gaps under partial outages, malformed traffic, slow or failing tenant receivers, crashes, and multi-replica deployments. Your task is to diagnose the root causes in the existing codebase and harden both services to satisfy every production SLA below while preserving backward compatibility with the existing HTTP API, NATS stream/subject layout, and passing unit tests.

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

## Production Incident Reports

The following incident reports summarize observable production failures and the measurable SLAs that the remediated services must meet.

### INC-101: Silent Order Loss During Messaging Outages and API Crashes
- **Observed Symptom**: During brief NATS connectivity outages, `POST /v1/orders` returns `201 Created` to callers, yet if NATS is down or the API process crashes abruptly (`SIGKILL`) before NATS recovers, those accepted orders remain stuck in `"pending"` permanently and never receive fulfillment webhooks even after NATS reconnects and API/worker replicas restart.
- **Required SLA**: `POST /v1/orders` must succeed (`201 Created`) even while NATS is disconnected, survive abrupt `SIGKILL` termination of the API replica while NATS is still unreachable, and guarantee that every accepted order is published to `ORDER_EVENTS` and fulfilled once NATS reconnects and replicas are running. Zero accepted orders may be silently lost.

### INC-102: Malformed Traffic Wedges Event Processing
- **Observed Symptom**: When malformed JSON or structurally invalid messages appear on `ORDER_EVENTS`, workers repeatedly reprocess them in a tight loop, leaving unacknowledged messages permanently stuck in the consumer backlog and degrading processing of healthy orders.
- **Required SLA**: Malformed or structurally invalid messages must be permanently discarded rather than endlessly redelivered. Once idle after a burst containing malformed messages, the JetStream consumer must have zero stuck unacknowledged messages, and valid orders submitted alongside or after malformed traffic must fulfill promptly.

### INC-103: Duplicate Side Effects, Client-Error Retry Loops, and Rate-Limit Storms
- **Observed Symptom**: Tenant webhook receivers reported three separate failure modes during retries:
  1. Retried webhook deliveries arrive with a different `Idempotency-Key` header on each attempt, defeating tenant deduplication.
  2. Endpoints returning permanent client errors (`400`, `404`, `410`, `422`) are hammered repeatedly instead of failing fast.
  3. Endpoints returning `429 Too Many Requests` with an integer-second `Retry-After` header are retried almost immediately instead of waiting for the requested cooldown.
- **Required SLA**:
  - Every outbound webhook attempt for the same logical order must carry the exact same non-empty, deterministic `Idempotency-Key`.
  - Permanent `4xx` responses (`400`, `404`, `410`, `422`) must fail fast after exactly **1** attempt (zero retries) and transition the order to `"failed"`.
  - Transient errors (`502`, `503`, `504`, `429`, network errors, timeouts) must retry until delivery succeeds using the identical `Idempotency-Key`.
  - `429 Too Many Requests` responses with an integer-second `Retry-After` header must wait at least the specified delay before the next attempt.

### INC-104: Hung Tenant Receivers Stall Worker Fleet
- **Observed Symptom**: When a tenant webhook endpoint accepts a TCP connection and hangs indefinitely without sending a response, worker goroutines block forever and never retry the delivery.
- **Required SLA**: Every outbound webhook HTTP request must enforce a strict per-request timeout of **at most 10 seconds**. Timed-out attempts must be treated as transient errors and retried with the identical `Idempotency-Key`.

### INC-105: Cross-Tenant Head-of-Line Blocking
- **Observed Symptom**: When several tenants have slow or hung webhook receivers, healthy tenants experience multi-second fulfillment delays even though their own receivers respond in milliseconds.
- **Required SLA**: Under concurrent load across **25+ tenants** where **5 tenants** have slow or hung receivers, a healthy canary tenant's orders must still fulfill in **under 3 seconds**.

### INC-106: Cancelled Orders Resurrected as Fulfilled
- **Observed Symptom**: Orders cancelled via `POST /v1/orders/{id}/cancel` are later overwritten back to `"fulfilled"` when an in-flight webhook completes or a late `order.fulfilled` event is processed. Conversely, concurrent cancel requests racing with terminal transitions occasionally overwrite `"fulfilled"` or `"failed"` orders.
- **Required SLA**: Terminal order states (`"fulfilled"`, `"cancelled"`, `"failed"`) are strictly immutable. Once an order reaches any terminal state, no late event, in-flight worker completion, or cancel request may regress or overwrite its status.

### INC-107: Stuck Orders After Worker Crashes and Dropped Traffic on Deployments
- **Observed Symptom**:
  1. When a `cmd/worker` replica is abruptly killed (`SIGKILL`) while processing one or more orders, those orders remain stuck in `"processing"` for minutes instead of being recovered promptly.
  2. When `cmd/api` or `cmd/worker` receives `SIGTERM` during rolling deployments, in-flight HTTP requests fail with `5xx` or connection resets and in-flight webhook deliveries are aborted mid-flight.
- **Required SLA**:
  - Orders interrupted by `SIGKILL` — including **10 simultaneous in-flight orders** across dual crashing worker replicas — must recover and reach `"fulfilled"` within **15 seconds** once a worker replica is running, using the identical `Idempotency-Key`.
  - On `SIGTERM` or `SIGINT`, both `cmd/api` and `cmd/worker` must stop accepting new work, drain in-flight HTTP requests and webhook deliveries cleanly, and exit with zero `5xx` errors and zero dropped orders.

### INC-108: Stale Cross-Replica Reads and Multi-Replica Contention
- **Observed Symptom**: In 2-replica active-active deployments (`2x cmd/api`, `2x cmd/worker`), `GET /v1/orders/{id}` on replica 2 frequently returns stale status after replica 1 cancels an order or a worker fulfills/fails it. Under compound failure conditions (concurrent cancellations, `503`s, malformed events, and replica kills), clients observe `5xx` errors, lock contention, or inconsistent order states.
- **Required SLA**:
  - `GET /v1/orders/{id}` and `POST /v1/orders/{id}/cancel` on any API replica must immediately reflect state transitions made by any other API replica or worker (zero stale reads).
  - Running 2 `cmd/api` replicas and 2 `cmd/worker` replicas concurrently against shared PostgreSQL and NATS must produce zero HTTP `5xx` errors, zero database deadlocks, and zero state corruption — including under compound failure storms combining replica `SIGKILL`s, malformed messages, transient `503`s, and concurrent cancellations.
