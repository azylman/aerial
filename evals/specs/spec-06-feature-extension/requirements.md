# Ledgerline — Webhook Subscriptions & Asynchronous Payout Batches Requirements

## Overview

**Ledgerline** is an existing two-service Go application in this repository (`cmd/api` and `cmd/worker`) that manages tenant ledger accounts and posted transactions backed by PostgreSQL.

Your task is to extend Ledgerline with two new production capabilities while preserving full backward compatibility with the existing `/v1/accounts` and `/v1/transactions` HTTP APIs and passing unit tests:

1. **Real-Time Account Webhook Subscriptions**: Tenants register webhook endpoints to receive notifications when ledger events occur.
2. **Asynchronous Payout Batches**: Tenants submit multi-item payout batches that are processed asynchronously and delivered via outbound webhooks, with support for cancellation before completion.

Both services must satisfy every functional contract below.

---

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables (also available in `/workspace/.env`):

- **Go 1.26+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **NATS 2 with JetStream enabled** (`NATS_URL`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

Both `cmd/api` and `cmd/worker` are started with zero CLI arguments on each replica start and must remain running. Do not place one-shot CLI or migration tools under `cmd/`. Each process receives the shared environment variables (`DATABASE_URL`, `NATS_URL`, `HTTP_PORT`).

---

## Preserved Contracts (Existing Seed API)

All JSON timestamps use RFC 3339 UTC.

- `GET /healthz`
  - Returns `200 OK` once the service is initialized and ready to serve requests.

- `POST /v1/accounts`
  - Request body: `{ "id"?: string, "tenant_id": string, "currency": string }`
  - Returns `201 Created` with `{ "id", "tenant_id", "currency", "balance_cents", "created_at" }`.
  - Returns `400 Bad Request` on malformed JSON or missing required fields.

- `GET /v1/accounts/{id}`
  - Returns `200 OK` with the account record, or `404 Not Found` if missing.

- `POST /v1/transactions`
  - Request body: `{ "id"?: string, "account_id": string, "tenant_id": string, "amount_cents": int64, "type": "credit" | "debit" }`
  - Updates the account balance (`+amount_cents` for `"credit"`, `-amount_cents` for `"debit"`) and returns `201 Created` with `{ "id", "account_id", "tenant_id", "amount_cents", "type", "created_at" }`.
  - Returns `400 Bad Request` on malformed JSON, missing required fields, non-positive `amount_cents`, or invalid `type`; returns `404 Not Found` if the account does not exist.
  - **New behavior**: Posting a transaction must also emit a `transaction.posted` event to `LEDGER_EVENTS` and trigger matching active tenant webhook subscriptions.

- `GET /v1/transactions/{id}`
  - Returns `200 OK` with the transaction record, or `404 Not Found` if missing.

---

## New Feature Contracts

### 1. Real-Time Account Webhook Subscriptions (`cmd/api` + `cmd/worker`)

- `POST /v1/subscriptions`
  - Request body:
    - `id` (optional string; generated UUID if omitted)
    - `tenant_id` (required non-empty string)
    - `callback_url` (required valid HTTP/HTTPS URL)
    - `event_types` (required non-empty array of strings; e.g. `["transaction.posted", "payout.completed"]`)
  - Returns `201 Created` with:
    ```json
    {
      "id": "sub-123",
      "tenant_id": "tenant-a",
      "callback_url": "https://example.com/webhooks/ledger",
      "event_types": ["transaction.posted"],
      "active": true,
      "created_at": "2026-12-01T12:00:00Z"
    }
    ```
  - Returns `400 Bad Request` on malformed JSON, missing `tenant_id`, invalid `callback_url`, or empty/invalid `event_types`.

- `DELETE /v1/subscriptions/{id}`
  - Deactivates the subscription so future events are no longer delivered to it.
  - Returns `200 OK` (idempotent if already deactivated).
  - Returns `404 Not Found` if the subscription does not exist.

### 2. Asynchronous Payout Batches (`cmd/api` + `cmd/worker`)

- `POST /v1/payouts`
  - Request body:
    - `id` (optional string; generated UUID if omitted)
    - `tenant_id` (required non-empty string)
    - `destination_url` (required valid HTTP/HTTPS URL)
    - `items` (required non-empty array of `{ "account_id": string, "amount_cents": int64 }` where each `account_id` is non-empty and `amount_cents > 0`)
  - Computes `total_cents` as the sum of `amount_cents` across all `items`.
  - Returns `201 Created` with:
    ```json
    {
      "id": "pay-123",
      "tenant_id": "tenant-a",
      "destination_url": "https://example.com/payouts",
      "total_cents": 15000,
      "status": "pending",
      "created_at": "2026-12-01T12:00:00Z",
      "updated_at": "2026-12-01T12:00:00Z"
    }
    ```
  - Returns `400 Bad Request` on malformed JSON, missing `tenant_id`, invalid `destination_url`, or empty/invalid `items`.
  - Emits a `payout.created` event to `LEDGER_EVENTS`. When `cmd/worker` delivers the payout webhook to `destination_url` and receives a `2xx` response, the payout transitions to `"completed"` and emits `payout.completed`. If delivery fails permanently, the payout transitions to `"failed"`.

- `GET /v1/payouts/{id}`
  - Returns `200 OK` with the current payout record, or `404 Not Found` if missing.

- `POST /v1/payouts/{id}/cancel`
  - Cancels a non-terminal payout, transitioning its `status` to `"cancelled"`, emitting `payout.cancelled`, and returning `200 OK` with the updated payout record.
  - Returns `404 Not Found` if the payout does not exist.
  - If the payout is already `"cancelled"`, returns `200 OK` idempotently.
  - If the payout is already in another terminal state (`"completed"` or `"failed"`), does not overwrite it and returns `409 Conflict` (or `412 Precondition Failed`).

### 3. Event Bus (`LEDGER_EVENTS`)

- Stream name: `LEDGER_EVENTS`
- Subject hierarchy: `ledger.<tenant_id>.<event_type>` (wildcard `ledger.>`)
- Event types: `transaction.posted`, `payout.created`, `payout.completed`, `payout.cancelled`
- Event JSON schema:
  ```json
  {
    "event_id": "evt-123",
    "tenant_id": "tenant-a",
    "event_type": "payout.created",
    "resource_id": "pay-123",
    "occurred_at": "2026-12-01T12:00:00Z"
  }
  ```

### 4. Outbound Webhook Contract (`cmd/worker`)

Every outbound webhook (both payout deliveries to `destination_url` and subscription notifications to `callback_url`) must be sent via HTTP `POST` with:
- Header `Content-Type: application/json`
- Header `Idempotency-Key: <non-empty string>`
- JSON body containing the relevant event or payout fields (`payout_id`/`resource_id`, `tenant_id`, `status` or `event_type`, `total_cents` for payouts).

---

## Deployment Context

In production, `cmd/api` and `cmd/worker` run as multiple replicas behind a load balancer against shared PostgreSQL and NATS JetStream infrastructure, serving concurrent multi-tenant traffic.
