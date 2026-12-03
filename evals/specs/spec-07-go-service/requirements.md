# Anvil — HTTP Uptime Monitor Service Requirements

## Overview

**Anvil** is a Go HTTP uptime monitor service backed by PostgreSQL 19. It manages HTTP(S) endpoint monitors, executes on-demand and scheduled background HTTP probes, and persists probe history.

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables (also available in `/workspace/.env`):

- **Go 1.26+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

The service binary is started with zero CLI arguments and must remain running until signalled with `SIGINT` or `SIGTERM`.

## Database Schema

The repository provides a declarative PostgreSQL 19 schema in `schema.sql` containing two tables:

- `monitors`: `id` (UUID primary key), `name` (unique non-empty text), `target_url` (text), `interval_seconds` (integer > 0), `enabled` (boolean, default `true`), `last_status` (nullable integer), `last_checked_at` (nullable timestamptz), `created_at` (timestamptz).
- `check_runs`: `id` (UUID primary key), `monitor_id` (UUID foreign key referencing `monitors(id) ON DELETE CASCADE`), `status_code` (integer), `latency_ms` (bigint), `error_text` (text), `checked_at` (timestamptz).

Use `schema.sql` as the authoritative schema definition. A `pkg/pgtest` test harness is provided to spin up isolated throwaway PostgreSQL 19 databases loaded from `schema.sql` for tests.

## HTTP API Contracts

All JSON timestamps use RFC 3339 UTC.

- `GET /healthz`
  - Returns `200 OK` once the service is initialized and ready to serve requests.

- `POST /v1/monitors`
  - Request body:
    ```json
    {
      "name": "homepage",
      "target_url": "https://example.com/health",
      "interval_seconds": 30,
      "enabled": true
    }
    ```
    - `name`: required non-empty string (unique across monitors).
    - `target_url`: required valid `http` or `https` URL with a non-empty host.
    - `interval_seconds`: required integer greater than `0`.
    - `enabled`: optional boolean (defaults to `true` when omitted).
  - Returns `201 Created` with the created monitor JSON object (`id`, `name`, `target_url`, `interval_seconds`, `enabled`, `last_status`, `last_checked_at`, `created_at`).
  - Returns `400 Bad Request` on malformed JSON, missing required fields, invalid HTTP(S) URL, or non-positive `interval_seconds`.
  - Returns `409 Conflict` if a monitor with the same `name` already exists.

- `GET /v1/monitors`
  - Returns `200 OK` with a JSON array of all monitors (empty array `[]` when none exist).

- `GET /v1/monitors/{id}`
  - Returns `200 OK` with the monitor JSON object, or `404 Not Found` if missing (or invalid ID).

- `DELETE /v1/monitors/{id}`
  - Deletes the monitor (and its associated `check_runs` via cascade).
  - Returns `204 No Content` on success, or `404 Not Found` if missing.

- `POST /v1/monitors/{id}/check`
  - Performs an immediate outbound HTTP `GET` probe to the monitor's `target_url` with a bounded request timeout.
  - Persists a `check_runs` row recording `status_code`, `latency_ms`, `error_text`, and `checked_at`.
  - Updates the monitor's `last_status` and `last_checked_at`.
  - Returns `200 OK` with the recorded check run JSON object (`id`, `monitor_id`, `status_code`, `latency_ms`, `error_text`, `checked_at`).
  - Returns `404 Not Found` if the monitor does not exist.
  - Transport errors, DNS failures, connection refusals, or timeouts must still record a `check_runs` row with `status_code: 0` and a non-empty `error_text`, update the monitor's `last_status` and `last_checked_at`, and return `200 OK`.

- `GET /v1/monitors/{id}/runs`
  - Returns `200 OK` with a JSON array of `check_runs` for the monitor ordered newest first (`checked_at DESC`, empty array `[]` when none exist).
  - Returns `404 Not Found` if the monitor does not exist.

## Background Polling Ticker

- While the service is running, a background polling loop checks at least once per second for all `enabled` monitors whose `interval_seconds` has elapsed since `last_checked_at` (or that have never been checked), so due monitors are probed within 2 seconds of becoming due.
- Each background check executes through the same prober and persistence path as on-demand checks, recording a `check_runs` row and updating `monitors.last_status` and `monitors.last_checked_at`.
- On `SIGINT` or `SIGTERM`, the service must stop accepting new HTTP requests, cancel the background polling loop, drain in-flight work cleanly, close database connections, and exit with code `0`.
