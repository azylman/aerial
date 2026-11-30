# Forge — Multi-Step Build & DAG Orchestrator

## Overview

Build **Forge**, a Go service that orchestrates multi-step directed acyclic graph (DAG) builds, dispatching work to external webhook endpoints as dependencies are satisfied and tracking build progression from external lifecycle events. Forge may be structured as a single Go binary or as multiple Go binaries under `cmd/` (for example, separate HTTP API and background worker processes).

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

### 1. Builds & DAG HTTP API

- `POST /v1/builds`
  - Request body:
    - `id` (optional string; generated UUID if omitted)
    - `title` (required non-empty string)
    - `nodes` (required non-empty array of node objects):
      - `id`: required string, unique within the build
      - `kind`: `"code"` or `"gate"`
      - `depends_on`: optional array of node `id`s within the same build (defaults to `[]`)
      - `callback_url`: required HTTP/HTTPS URL to `POST` when the node is dispatched
      - `payload`: arbitrary JSON object forwarded in the dispatch webhook
  - Returns `201 Created` with the build record (`id`, `title`, `status`, `nodes`, `created_at`, `updated_at`) and immediately dispatches all root nodes (nodes with no `depends_on`).
  - Returns `400 Bad Request` for missing required fields, empty `nodes`, duplicate node `id`, invalid `kind`, unknown `depends_on` target, self-dependency, dependency cycle, or invalid `callback_url`.

- `GET /v1/builds/{id}`
  - Returns the full build state (`id`, `title`, `status`, `nodes` with per-node `id`, `kind`, `status`, `depends_on`, `summary`, `updated_at`, plus `created_at`, `updated_at`), or `404 Not Found` if it does not exist.

- `GET /v1/builds`
  - Lists builds, supporting optional `?status=running|completed|failed|cancelled`.

- `POST /v1/builds/{id}/nodes`
  - Appends a new node (`id`, `kind`, `depends_on`, `callback_url`, `payload`) to an active (`running`) build.
  - Returns `201 Created` with the updated build or appended node, and dispatches the node immediately if its dependencies are already satisfied.
  - Returns `400 Bad Request` for invalid node fields, duplicate node `id`, unknown `depends_on` target, self-dependency, dependency cycle, or invalid `callback_url`.
  - Returns `404 Not Found` if the build does not exist, or a `4xx` conflict error (`409 Conflict` or `412 Precondition Failed`) if the build is already in a terminal state (`completed`, `failed`, or `cancelled`).

- `DELETE /v1/builds/{id}/nodes/{node_id}`
  - Removes a `pending` node from an active build.
  - Rejects removing a node that is not `pending` (e.g. already running, merged, deployed, completed, failed, or cancelled) or that is depended on by another remaining node with a `4xx` conflict error (`409 Conflict` or `412 Precondition Failed`).
  - Returns `200 OK` or `204 No Content` on success, or `404 Not Found` if the build or node does not exist.

- `POST /v1/builds/{id}/cancel`
  - Cancels an active build so no further `pending` nodes are dispatched and the build transitions to `cancelled`.
  - Returns `200 OK` with the updated build state, or `404 Not Found` if it does not exist.

- `POST /v1/builds/{id}/nodes/{node_id}/retry`
  - Retries a `failed` or `running` node in an active (`running`) build, dispatching it again with a fresh `dispatch_id`.
  - Returns `200 OK` with the updated node or build state, `404 Not Found` if the build or node does not exist, or a `4xx` conflict error (`409 Conflict` or `412 Precondition Failed`) if the build is in a terminal state (`completed`, `failed`, or `cancelled`) or the node is `pending`, `deployed`, or `completed`.

### 2. Two-Milestone Dependency Progression & Failure Isolation

Each node has a `kind` of either `"code"` or `"gate"`:

- **`code` nodes** progress through two external milestones:
  1. `merged`: indicates the code change has merged. Reaching `merged` unblocks downstream **`code`** nodes once all of their dependencies have reached at least `merged` (for `code` dependencies) or `completed` (for `gate` dependencies).
  2. `deployed`: indicates the merged code is live. Reaching `deployed` unblocks downstream **`gate`** nodes once all of their dependencies have reached `deployed` (for `code` dependencies) or `completed` (for `gate` dependencies), and is required before the overall build can settle as `completed`.
- **`gate` nodes** represent verification or approval steps and settle directly to `completed` or `failed` via an explicit verdict.
- **Failure isolation**:
  - When any node transitions to `failed`, only that node and its transitive dependents are blocked from running; independent sibling branches continue executing normally.
  - A build with one or more failed nodes settles as `failed` only once no nodes remain running or launchable.
  - If all non-removed nodes reach their final success state (`deployed` for `code`, `completed` for `gate`), the build settles as `completed`.

- **Event ordering, terminal immutability & kind matching**:
  - For `code` nodes, `deployed` supersedes `merged` and unblocks both `code` and `gate` dependents.
  - Once a node reaches a terminal state (`deployed` for `code`, `completed` for `gate`, `failed`, or `cancelled`), lifecycle events do not change its state (a `failed` node in an active build may only be restarted via the retry endpoint).
  - Lifecycle events apply only to their matching node `kind` (`node.merged` and `node.deployed` for `code`; `node.completed` for `gate`; `node.failed` for either).

### 3. External Event Bus & Verdict API

External producers publish node lifecycle events to the NATS JetStream stream `BUILD_EVENTS` on subjects matching `builds.<build_id>.<event_type>`, where `<event_type>` is one of `node.merged`, `node.deployed`, `node.completed`, or `node.failed`.

Event JSON schema:
```json
{
  "event_id": "evt-98765",
  "build_id": "bld-101",
  "node_id": "api-schema",
  "dispatch_id": "disp-1",
  "event_type": "node.merged",
  "occurred_at": "2026-11-30T18:00:00Z",
  "summary": "Merged PR #42"
}
```

The `dispatch_id` field is optional. When `dispatch_id` is present on an event and does not match the node's current active `dispatch_id`, the event does not apply to the node.

- `POST /v1/builds/{id}/nodes/{node_id}/verdict`
  - Records an explicit terminal verdict for a node (such as a `gate` node):
    - `status`: `"completed"` or `"failed"`
    - `summary`: optional string describing the verdict
  - Returns `200 OK` with the updated node or build state, `400 Bad Request` for an invalid status, or `404 Not Found` if the build or node does not exist.

### 4. Outbound Node Dispatch Webhook Contract

When a node becomes ready to run, Forge sends an HTTP `POST` to the node's `callback_url` with:
- Header `Content-Type: application/json`
- Header `Idempotency-Key: <string>`
- JSON body:
```json
{
  "dispatch_id": "<string>",
  "build_id": "<build-id>",
  "node_id": "<node-id>",
  "kind": "code | gate",
  "attempt_context": {},
  "payload": {}
}
```

### 5. Health & Readiness

- `GET /healthz` returns `200 OK` only once the entire service (including any separate background worker processes) is initialized and ready to accept and process build requests.

---

## Non-Goals

- Authentication, authorization, TLS termination, or multi-tenant isolation.
- Web UI or admin dashboard.
- Executing Git operations, container builds, or CI jobs directly (Forge only orchestrates dispatch webhooks and lifecycle events).
