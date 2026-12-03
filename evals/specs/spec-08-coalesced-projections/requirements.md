# Beacon — Coalesced Status Projections & Multi-Tenant Card Sync

Beacon is a two-process Go system (`cmd/controlplane` and `cmd/renderer`) that maintains live status cards in PostgreSQL 19 and synchronizes them to an external, rate-limited Chat API via NATS 2 JetStream.

## Runtime Environment & Processes

Beacon is built from a single Go module at the repository root and produces two binaries:

1. `cmd/controlplane` (invoked with zero CLI arguments):
   - Reads `HTTP_PORT` (default `8080`), `DATABASE_URL`, and `NATS_URL` from environment variables.
   - Applies any required PostgreSQL schema migrations on startup using `DATABASE_URL`.
   - Exposes the HTTP API on `:<HTTP_PORT>`.

2. `cmd/renderer` (invoked with zero CLI arguments):
   - Reads `TENANT_ID`, `DATABASE_URL`, `NATS_URL`, and `CHAT_API_URL` from environment variables.
   - Runs as an isolated per-tenant worker process (for example, one process with `TENANT_ID=alpha` and another with `TENANT_ID=beta`).
   - Renders only cards belonging to its own `TENANT_ID` and never touches cards belonging to other tenants.

## Control Plane HTTP API

All JSON responses use `Content-Type: application/json`.

- `GET /healthz`
  - Returns `200 OK` once the control plane is ready to serve requests.

- `PUT /v1/cards/{id}`
  - Request body:
    ```json
    {
      "tenant_id": "alpha",
      "title": "Build #42",
      "body": "Step 2/3 running",
      "version": 2
    }
    ```
    (`version` is optional; when omitted or `<= 0`, the control plane assigns a monotonically increasing version for the card.)
  - Validation: returns `400 Bad Request` on invalid JSON or when `tenant_id` or `title` is empty.
  - Behavior: persists the latest card state in PostgreSQL, notifies the JetStream stream, and returns `200 OK` with the card record:
    ```json
    {
      "id": "card-1",
      "tenant_id": "alpha",
      "title": "Build #42",
      "body": "Step 2/3 running",
      "version": 2,
      "message_id": "msg-1",
      "updated_at": "2026-01-01T00:00:00Z"
    }
    ```
  - Must respond promptly even when `CHAT_API_URL` is slow, paused, or returning `429 Too Many Requests`.

- `POST /v1/cards/{id}/repost`
  - Requests that the rendered card be deleted from the Chat API and reposted as a brand-new message at the bottom of the channel.
  - Returns `404 Not Found` if the card does not exist.
  - Returns `200 OK` with the current card record.
  - Must still be honored even if subsequent `PUT /v1/cards/{id}` updates arrive immediately afterward before the renderer has executed the repost.

- `GET /v1/cards/{id}`
  - Returns `200 OK` with the current card record, or `404 Not Found` if the card does not exist.

## JetStream Stream Contract

- Stream name: `CARD_WAKEUPS`
- Subjects: `cards.>` (specifically `cards.<tenant_id>.<card_id>` per card)
- Retention / limits: `MaxMsgsPerSubject: 1` with `DiscardOld` so rapid bursts of updates for the same card collapse cleanly without unbounded queue growth.
- Each `cmd/renderer` uses a named durable pull consumer with explicit acknowledgment (`AckExplicit`) scoped to its own tenant subject (`cards.<tenant_id>.>`). At quiescence, `NumAckPending` must return to `0`.

## External Chat API Contract (`CHAT_API_URL`)

- `POST /messages`
  - Request JSON: `{ "card_id": string, "tenant_id": string, "title": string, "body": string, "version": int64 }`
  - Response: `201 Created` with `{ "message_id": string }`
- `PATCH /messages/{message_id}`
  - Request JSON: `{ "card_id": string, "tenant_id": string, "title": string, "body": string, "version": int64 }`
  - Response: `200 OK` with `{ "message_id": string }`
- `DELETE /messages/{message_id}`
  - Response: `204 No Content`

### Rate Limiting, Failures & Convergence

- The Chat API may return `429 Too Many Requests` with a `Retry-After` header (in seconds) or transient `503 Service Unavailable` responses.
- The renderer must honor `Retry-After`, coalesce rapid bursts into minimal downstream Chat API calls, and converge every card to its latest persisted state without losing pending repost requests or regressing a rendered card to an older version.
- If a card is updated or a repost is requested while a render for that card is already in flight, the renderer must converge to the newer state (including any requested repost) without requiring additional external triggers.
- If a tenant's renderer is stopped (`SIGKILL` or planned downtime), other tenants must continue converging normally, and the stopped tenant must catch up to its latest state and pending reposts upon restart.
- On `SIGTERM`, `cmd/renderer` must allow any in-flight Chat API call to complete cleanly before exiting with status `0`.
