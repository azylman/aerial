---
name: system-updates
description: >-
  Safely check status, request allowlisted updates (Core, VM runtime, Desktop
  app, or all), and cancel pending or lease-expired update requests through the
  standard `updates` MCP server exposed by `setup-wizard` at `POST /mcp`. Use
  when asked to check for Aerial updates, run or queue a system update, or
  cancel an active update request.
---

# System Updates

Manage Aerial system updates through the standard `updates` MCP server exposed by `setup-wizard` (`POST /mcp`). Only allowlisted action enums cross the VM-to-host boundary, and mutating calls are always gated by admin-only one-click Discord approval cards (`approvals/stage_approval`) plus defense-in-depth `X-Aerial-Approved: true` enforcement inside `setup-wizard`.

## 1. Admin Gating

- Only **verified admins** (`is_admin: true`) may request or cancel system updates.
- If a non-admin user asks to trigger, queue, or cancel an update, refuse politely and do not stage an approval card or call mutating tools.
- Never stage an approval card expecting a non-admin to click it (Discord approval buttons are restricted to configured `admin_users`).

## 2. Always Check Status First

Before proposing, requesting, or cancelling any update, call `updates_get_status` (read-only, no approval required).

Report these fields from the response accurately:
- **`host_online` and `host_last_seen_at`**: `host_online` is `true` only when the Desktop host poller checked in within the last 60 seconds.
- **`core_pin`**: `current_commit`, `latest_commit`, `next_commit`, `update_available`, `pending_checkpoints`, and `changed_services` (when available).
- **`active_request` and `last_request`**: `id`, `action`, `status` (`pending`, `running`, `completed`, `failed`, `cancelled`, `expired`), `summary`, `error`, and expiry timestamps (`expires_at` / `lease_expires_at`).

### Honest Availability & Queue Messaging

- **When `host_online` is `false`**:
  - **Never** claim a VM or Desktop update will run immediately.
  - Explain that `update_vm`, `update_desktop`, and `update_all` stay queued as `pending` for up to **24 hours** until the host Desktop app comes back online and polls `setup-wizard` (if it stays offline past 24 hours, the request expires).
  - Clarify that **`update_core`** executes directly inside the cluster (60-second timeout) and succeeds immediately even while the host is asleep or offline.
- **When `pending_checkpoints > 0` (multi-checkpoint Core jump)**:
  - Explain clearly that each `update_core` or `update_all` run applies **one checkpoint** only (`next_commit`), not the entire jump to `latest_commit`.
  - The next checkpoint runs only after the current rollout settles; check `updates_get_status` again after it completes to proceed to the next stop.
- **When `active_request` is already `pending` or `running`**:
  - Do not blindly queue a second update. Report the existing request's `id`, `action`, `status`, and expiry/lease window first.
  - Active non-expired `running` requests cannot be cancelled (`409 Conflict`).
  - Only `pending` requests and `running` requests whose **45-minute lease** has expired may be cancelled.

## 3. Allowlisted Actions

Only these exact action enum values are accepted by `updates_request_update`:

- `update_core` — Updates the Aerial Core pin directly inside `setup-wizard` (works when `host_online` is `false`).
- `update_vm` — Queues a VM runtime image update for the Desktop host poller.
- `update_desktop` — Queues a Desktop app self-update for the Desktop host poller (reports completion or error on next launch).
- `update_all` — Queues a full update executed by the Desktop host poller strictly in order: **VM -> Core (1 checkpoint) -> Desktop**.

Never attempt to pass arbitrary URLs, image tags, commit SHAs, or shell commands.

## 4. Stage Mutating Calls Behind `approvals/stage_approval`

Mutating calls (`updates_request_update` and `updates_cancel_request`) **must** be staged as deterministic one-click Discord approval cards via `approvals` -> `stage_approval`. Direct agent calls omit `X-Aerial-Approved: true` and fail closed inside `setup-wizard`.

- **Never** try to bypass approval gates, hand-edit image tags in manifests/overrides, or instruct users to SSH into the host for routine updates.
- Always include concrete details in the top-level `summary` (action, host online state, current Core pin commit, checkpoint notice if `pending_checkpoints > 0`, or target request `id` for cancellations).
- Include a safe `dismiss` option with `actions: []` and no `wake_prompt`.
- Set a bounded `ttl_seconds` (for example, `3600` or `86400`) and a deterministic `idempotency_key`.
- After staging the card, reply briefly and end the turn—never poll `get_approval`.

### Example: Request an Update

```json
{
  "title": "Request System Update (update_core)",
  "summary": "**Request Update**\n- **Action:** `update_core`\n- **Host Online:** false (Core updates run directly in-cluster)\n- **Current Core Pin:** `<current_commit>` -> `<next_or_latest_commit>`",
  "channel_id": "<active_thread_or_channel_id>",
  "idempotency_key": "system-update-core-<short_sha>",
  "ttl_seconds": 3600,
  "options": [
    {
      "id": "approve_update",
      "label": "Run Core Update",
      "style": "primary",
      "summary": "Call updates/updates_request_update with action update_core",
      "actions": [
        {
          "server": "updates",
          "tool": "updates_request_update",
          "arguments": {
            "action": "update_core"
          }
        }
      ]
    },
    {
      "id": "dismiss",
      "label": "Dismiss",
      "style": "secondary",
      "summary": "Do not request an update",
      "actions": []
    }
  ]
}
```

### Example: Cancel a Request

Stage `updates_cancel_request` with the exact `id` returned by `updates_get_status` (only when `status` is `pending` or its `running` 45-minute lease has expired):

```json
{
  "server": "updates",
  "tool": "updates_cancel_request",
  "arguments": {
    "id": "<request_id>"
  }
}
```

## 5. Configuration & Opt-Out (`mcp_servers.common.updates`)

`eri` registers `updates` automatically for the main Discord runtime via its built-in core MCP registry (`http://setup-wizard.default.svc.cluster.local:8090/mcp`, with `updates_request_update` and `updates_cancel_request` approval-gated). No `config.yaml` entry is required for Discord.

Isolated tool-profile runtimes (`tool_profiles`) do **not** receive core MCP registry defaults automatically. To expose `updates` to a named tool profile, declare `mcp_servers.common.updates` explicitly in `config.yaml` alongside the profile's `allowed_tools`.

To override the URL or approval policy, declare `mcp_servers.common.updates` explicitly in `config.yaml`. To opt out permanently, set `disabled: true`:

```yaml
mcp_servers:
  common:
    updates:
      disabled: true
```

Both `updates_request_update` and `updates_cancel_request` are additionally enforced server-side via `X-Aerial-Approved: true` and Kubernetes `SubjectAccessReview` (`aerial.io/updates`).
