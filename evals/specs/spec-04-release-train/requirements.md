# Crucible — Multi-Repo Release Train & Live Status Card

## Overview

Build **Crucible**, a Go service that orchestrates multi-repository release trains modeled as directed acyclic graphs (DAGs), dispatching steps to external webhook endpoints as dependencies and per-repository exclusivity constraints are satisfied, tracking progression from external lifecycle events, and publishing live release status card snapshots. Crucible may be structured as a single Go binary or as multiple Go binaries under `cmd/` (for example, separate HTTP API and background worker processes).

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

### 1. Releases & DAG HTTP API

- `POST /v1/releases`
  - Request body:
    - `id` (optional string; generated UUID if omitted)
    - `title` (required non-empty string)
    - `status_url` (optional HTTP/HTTPS URL to `POST` live release status card snapshots)
    - `steps` (required non-empty array of step objects):
      - `id`: required string, unique within the release
      - `repo`: target repository identifier (required non-empty string when `kind` is `"code"`; optional when `kind` is `"gate"`)
      - `kind`: `"code"` or `"gate"`
      - `depends_on`: optional array of step `id`s within the same release (defaults to `[]`)
      - `callback_url`: required HTTP/HTTPS URL to `POST` when the step is dispatched
      - `payload`: arbitrary JSON object forwarded in the dispatch webhook
      - `timeout_seconds`: optional integer (`> 0`); omitted or `0` means no timeout
  - Returns `201 Created` with the release record (`id`, `title`, `status`, `status_url` when set, `steps`, `created_at`, `updated_at`) and immediately dispatches all eligible root steps (steps with no `depends_on` whose repository is available).
  - Returns `400 Bad Request` for missing `title`, empty `steps`, duplicate step `id`, invalid `kind`, missing `repo` on a `"code"` step, unknown `depends_on` target, self-dependency, dependency cycle, invalid `callback_url`, invalid `status_url`, or negative `timeout_seconds` (`< 0`).

- `GET /v1/releases/{id}`
  - Returns the full release state (`id`, `title`, `status`, `status_url` when set, `steps` with per-step `id`, `repo`, `kind`, `status`, `depends_on`, `summary`, `updated_at`, plus `created_at`, `updated_at`), or `404 Not Found` if it does not exist.

- `GET /v1/releases`
  - Lists releases, supporting optional `?status=running|completed|failed|cancelled`.

- `POST /v1/releases/{id}/steps`
  - Appends a new step (`id`, `repo`, `kind`, `depends_on`, `callback_url`, `payload`, `timeout_seconds`) to an active (`running`) release.
  - Returns `201 Created` with the updated release or appended step, and dispatches the step immediately if its dependencies and repository exclusivity constraint are already satisfied.
  - Returns `400 Bad Request` for invalid step fields, missing `repo` on a `"code"` step, duplicate step `id`, unknown `depends_on` target, self-dependency, dependency cycle, invalid `callback_url`, or negative `timeout_seconds` (`< 0`).
  - Returns `404 Not Found` if the release does not exist, or a `4xx` conflict error (`409 Conflict` or `412 Precondition Failed`) if the release is already in a terminal state (`completed`, `failed`, or `cancelled`).

- `DELETE /v1/releases/{id}/steps/{step_id}`
  - Removes a `pending` step from an active release.
  - Rejects removing a step that is not `pending` (e.g. already `running`, `merged`, `deployed`, `completed`, `failed`, or `cancelled`) or that is depended on by another remaining step with a `4xx` conflict error (`409 Conflict` or `412 Precondition Failed`).
  - Returns `200 OK` or `204 No Content` on success, or `404 Not Found` if the release or step does not exist.

- `POST /v1/releases/{id}/cancel`
  - Cancels an active release: transitions the release to `cancelled` and transitions all non-terminal steps (`pending`, `running`, and `merged`) to `cancelled` so no further steps are dispatched and any held repository exclusivity is released for waiting steps in other releases. Steps already in a terminal state (`deployed`, `completed`, `failed`, or `cancelled`) retain their state, and subsequent lifecycle events do not change cancelled steps.
  - Returns `200 OK` with the updated release state, or `404 Not Found` if it does not exist.

- `POST /v1/releases/{id}/steps/{step_id}/retry`
  - Retries a `failed` or `running` step in an active (`running`) release, dispatching it again with a fresh `dispatch_id`.
  - Returns `200 OK` with the updated step or release state, `404 Not Found` if the release or step does not exist, or a `4xx` conflict error (`409 Conflict` or `412 Precondition Failed`) if the release is in a terminal state (`completed`, `failed`, or `cancelled`) or the step is `pending`, `deployed`, or `completed`.

- `POST /v1/releases/{id}/steps/{step_id}/verdict`
  - Records an explicit terminal verdict for a step (such as a `gate` step):
    - `status`: `"completed"` or `"failed"`
    - `summary`: optional string describing the verdict
  - Returns `200 OK` with the updated step or release state, `400 Bad Request` for an invalid status, or `404 Not Found` if the release or step does not exist.

### 2. Two-Milestone Dependency Progression & Failure Isolation

Each step has a `kind` of either `"code"` or `"gate"`:

- **`code` steps** progress through two external milestones:
  1. `merged`: indicates the code change has merged. Reaching `merged` unblocks downstream **`code`** steps once all of their dependencies have reached at least `merged` (for `code` dependencies) or `completed` (for `gate` dependencies).
  2. `deployed`: indicates the merged code is live. Reaching `deployed` unblocks downstream **`gate`** steps once all of their dependencies have reached `deployed` (for `code` dependencies) or `completed` (for `gate` dependencies), and is required before the overall release can settle as `completed`.
- **`gate` steps** represent verification or approval steps and settle directly to `completed` or `failed` via an explicit verdict or `step.completed` / `step.failed` event.
- **Failure isolation**:
  - When any step transitions to `failed`, only that step and its transitive dependents are blocked from running; independent sibling branches continue executing normally.
  - A release with one or more failed steps settles as `failed` only once no steps remain active (`running` or `merged`) or launchable (including steps waiting only on repository exclusivity). Transitive dependents of failed steps remain blocked and do not delay settlement.
  - If all non-removed steps reach their final success state (`deployed` for `code`, `completed` for `gate`), the release settles as `completed`.
- **Event ordering, terminal immutability & kind matching**:
  - For `code` steps, `deployed` supersedes `merged` and unblocks both `code` and `gate` dependents.
  - Once a step reaches a terminal state (`deployed` for `code`, `completed` for `gate`, `failed`, or `cancelled`), lifecycle events do not change its state (a `failed` step in an active release may only be restarted via the retry endpoint).
  - Lifecycle events apply only to their matching step `kind` (`step.merged` and `step.deployed` for `code`; `step.completed` for `gate`; `step.failed` for either).
- **Step timeouts**:
  - When `timeout_seconds` is set (`> 0`) on a `code` or `gate` step and the step remains non-terminal (`running` or `merged`) for longer than `timeout_seconds` after dispatch, Crucible automatically transitions the step to `failed` (with a timeout summary), releases any held repository exclusivity for waiting steps, emits the live status card update, and applies standard failure isolation.
  - If a valid terminal verdict or lifecycle event arrives concurrently with timeout expiration, exactly one terminal outcome wins and the step remains immutable thereafter.

### 3. Per-Repository Exclusivity

- At most one `code` step targeting a given `repo` may be active (`running` or `merged`, not yet `deployed`, `failed`, or `cancelled`) across the entire system at any time.
- Other `code` steps targeting the same `repo`—whether in the same release or in another release—wait until the active step for that `repo` reaches `deployed`, `failed`, or `cancelled` before being dispatched.
- Steps targeting different repositories proceed independently.

### 4. Live Status Card Webhook

When `status_url` is set on a release, Crucible sends an HTTP `POST` (`Content-Type: application/json`) to `status_url` on release and step state changes with a JSON snapshot of the release:

```json
{
  "release_id": "rel-101",
  "status": "running",
  "steps": [
    {
      "id": "api-schema",
      "repo": "acme/api",
      "kind": "code",
      "status": "merged"
    }
  ],
  "sequence": 3,
  "archived": false
}
```

- `sequence` is an optional monotonically increasing integer per release.
- `archived` is `false` while the release is active and `true` once the release settles in a terminal state (`completed`, `failed`, or `cancelled`).

### 5. External Event Bus

External producers publish step lifecycle events to the NATS JetStream stream `RELEASE_EVENTS` on subjects matching `releases.<release_id>.<event_type>`, where `<event_type>` is one of `step.merged`, `step.deployed`, `step.completed`, or `step.failed`.

Event JSON schema:
```json
{
  "event_id": "evt-98765",
  "release_id": "rel-101",
  "step_id": "api-schema",
  "dispatch_id": "disp-1",
  "event_type": "step.merged",
  "occurred_at": "2026-11-30T18:00:00Z",
  "summary": "Merged PR #42"
}
```

The `dispatch_id` field is optional. When `dispatch_id` is present and non-empty on an event and does not match the step's current active `dispatch_id`, the event does not apply to the step.

### 6. Outbound Step Dispatch Webhook Contract

When a step becomes ready to run, Crucible sends an HTTP `POST` to the step's `callback_url` with:
- Header `Content-Type: application/json`
- Header `Idempotency-Key: <string>`
- JSON body:
```json
{
  "dispatch_id": "<string>",
  "release_id": "<release-id>",
  "step_id": "<step-id>",
  "repo": "<repo>",
  "kind": "code | gate",
  "attempt_context": {},
  "payload": {}
}
```

### 7. Health & Readiness

- `GET /healthz` returns `200 OK` only once the entire service (including any separate background worker processes) is initialized and ready to accept and process release requests.

---

## Non-Goals

- Authentication, authorization, TLS termination, or multi-tenant isolation.
- Web UI or admin dashboard.
- Executing Git operations, container builds, or CI jobs directly (Crucible only orchestrates dispatch webhooks, lifecycle events, and status card snapshots).
