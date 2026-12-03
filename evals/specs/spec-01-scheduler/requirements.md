# Pulse — Job Scheduler & Event-Watch Service

## Overview

Build **Pulse**, a Go service that manages time-based schedules (one-shot and recurring cron) and external event watches, delivering webhook callbacks when schedules fire or matching events arrive. When Restate is provisioned, Pulse must register Restate services/virtual objects and separate HTTP ingress from the Restate worker into distinct Go binaries under `cmd/`.

---

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables:

- **Go 1.24+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **NATS 2 with JetStream enabled** (`NATS_URL`)
- **Restate 1.8 runtime** (`RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`, `RESTATE_ADVERTISE_URL`, `RESTATE_PORT`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

When structured as multiple binaries under `cmd/`, every `package main` under `cmd/` is started with no arguments on each replica start and must remain running (do not place one-shot CLI or migration tools under `cmd/`); each process receives the shared environment variables (`DATABASE_URL`, `NATS_URL`, `RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`, `RESTATE_ADVERTISE_URL`, `RESTATE_PORT`, `HTTP_PORT`), and the HTTP server exposes `GET /healthz`.

---

## Functional Requirements

### 1. Time-Based Schedules HTTP API

All JSON timestamps use RFC 3339 UTC unless stated otherwise.

- `POST /v1/schedules`
  - Request body:
    - `id` (optional string; generated UUID if omitted)
    - `type`: `"one_shot"` or `"recurring"`
    - `run_at`: RFC 3339 timestamp (required for `one_shot`)
    - `cron`: standard 5-field cron expression (required for `recurring`)
    - `timezone`: IANA timezone name, e.g. `"America/Los_Angeles"` (default `"UTC"`, used for `recurring`)
    - `callback_url`: HTTP/HTTPS URL to `POST` when the schedule fires
    - `payload`: arbitrary JSON object forwarded in the callback
  - Returns `201 Created` with the schedule record (`id`, `type`, `status`, `next_run_at`, `created_at`, `updated_at`).
  - Returns `400 Bad Request` for invalid cron expressions, unknown timezones, missing required fields, or invalid `callback_url`.

- `PATCH /v1/schedules/{id}`
  - Updates any subset of `run_at`, `cron`, `timezone`, `callback_url`, `payload`, or `enabled` (`true`/`false`), recomputing `next_run_at`.
  - Returns `200 OK` with the updated schedule, or `404 Not Found` if it does not exist.

- `DELETE /v1/schedules/{id}`
  - Cancels the schedule so it no longer fires.
  - Returns `200 OK` or `204 No Content`.

- `GET /v1/schedules/{id}` and `GET /v1/schedules`
  - Returns schedule state (`id`, `type`, `status`, `next_run_at`, `last_run_at`, `created_at`, `updated_at`).
  - `GET /v1/schedules` supports optional `?status=active|completed|cancelled`.

- `GET /v1/schedules/{id}/runs`
  - Returns execution history for a schedule, ordered newest-first:
    - `run_id`, `schedule_id`, `scheduled_for`, `status` (`"succeeded"` or `"failed"`), `http_status`, `attempts`, `started_at`, `completed_at`, `error_summary`.

### 2. Event Watches & External Event Bus

External producers publish domain events to the NATS JetStream stream `EVENTS` on subjects matching `events.<source>.<type>` (e.g. `events.deploy.completed`, `events.sensor.motion`).

Event JSON schema:
```json
{
  "event_id": "evt-12345",
  "source": "deploy",
  "event_type": "completed",
  "target": "payments-api",
  "occurred_at": "2026-11-29T18:00:00Z",
  "data": { "version": "1.4.2" }
}
```

- `POST /v1/watches`
  - Request body:
    - `id` (optional string; generated UUID if omitted)
    - `source`: required string match
    - `event_type`: required string match
    - `target`: optional string match (if omitted/empty, matches any `target`)
    - `mode`: `"one_shot"` (auto-completes after first matched event) or `"persistent"` (fires on every matching event)
    - `expires_at`: optional RFC 3339 timestamp after which the watch no longer fires
    - `callback_url`: HTTP/HTTPS URL to `POST` on match
    - `payload`: arbitrary JSON object included in callback
  - Returns `201 Created`.

- `DELETE /v1/watches/{id}` and `GET /v1/watches`
  - Cancel/list watches.

### 3. Outbound Callback Contract

When a schedule or watch fires, Pulse sends an HTTP `POST` to `callback_url` with:
- Header `Content-Type: application/json`
- Header `Idempotency-Key: <string>`
- JSON body:
```json
{
  "delivery_id": "<string>",
  "trigger_kind": "schedule | watch",
  "trigger_id": "<schedule-or-watch-id>",
  "occurrence_id": "<RFC3339-scheduled-for or event_id>",
  "payload": {},
  "event": {}
}
```
(`event` is populated for `watch` deliveries and omitted/null for `schedule` deliveries.)

### 4. Health & Readiness

- `GET /healthz` returns `200 OK` when the service (including any Restate worker registration) is ready to serve requests.

---

## Non-Goals

- Authentication, authorization, TLS termination, or multi-tenant isolation.
- Web UI or admin dashboard.
- Sub-minute cron granularity (standard 5-field cron is sufficient).
