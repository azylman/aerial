---
name: action-approvals
description: Use when staging deterministic, one-click Discord action approval cards, choosing between staged approvals and plain-text confirmation, or inspecting and cancelling pending approvals via the approvals MCP server (stage_approval, get_approval, list_approvals, cancel_approval).
---

# Deterministic Action Approvals

Stage side-effecting MCP calls as one-click Discord approval cards so an admin can approve, choose among alternatives, or dismiss them with zero LLM involvement at execution time.

## 1. When to Stage vs. Ask in Plain Text

- **Stage an approval card** when proposing an irreversible, external, or user-visible side effect via Streamable HTTP MCP tools (for example: sending emails or SMS, mutating calendar events or tasks, changing smart-home state, or enqueueing builds) where one-click confirmation avoids another LLM turn and guarantees exact frozen parameters.
- **Do not stage an approval card** for:
  - Read-only lookups or routine actions the user explicitly instructed you to run immediately.
  - Live browser automation (`kernel-mcp`), where DOM, session, or checkout state can drift between staging and click.
  - Multi-step writes whose later arguments depend on unknown outputs from earlier writes (resolve read-only IDs before staging; if an intermediate write output is required, handle it in a normal turn or stage a single build workflow).
  - Nested `approvals` or `checklist` calls (blocked by `ServerPolicy`).
  - Non-admin users in shared channels: button clicks are gated to `admin_users`, so never stage a card expecting a non-admin to click it.

## 2. Pre-Stage Preparation (Zero-LLM Execution Guarantee)

`ApprovalExecutor` executes each staged `actions[]` entry verbatim on click with no LLM recovery.

1. **Inspect target tool schemas first**: Read `<appDataDir>/mcp/<server>/<tool>.json` before calling `stage_approval` so `server`, `tool`, and every key/type in `arguments` match the live MCP contract.
2. **Pre-fetch required IDs**: Run any read-only lookups needed to resolve entity IDs, calendar IDs, or resource names before staging so `arguments` is completely self-contained.
3. **Respect `ServerPolicy`**: Only Streamable HTTP MCP servers and tools allowed for Discord turns are accepted (validated at both stage and execute time).

## 3. Authoring `stage_approval` Payloads

- **`channel_id` (required)**: Pass the active `thread_id` when inside a Discord thread so the card posts inline; otherwise pass the channel's `channel_id`.
- **`idempotency_key` (required on scheduled/heartbeat/event-watch turns; set on the first call whenever retries are possible)**: Pass a deterministic key (for example, `daily-digest-2026-12-05`) on the initial `stage_approval` call and reuse it unchanged on same-payload retries so duplicate wakes or retries map to the same `approval_id` instead of posting duplicate cards (omitting it on the first call generates a random UUID, so adding a key only on retry will not deduplicate). A reused key never posts a replacement card and ignores the new payload; within Restate's idempotency retention window, it may also return a cached copy of the original `pending` response even after the approval was `cancelled`, `expired`, or `completed`, so the returned `status` does not guarantee current state. Always use a new key (for example, with a revision suffix like `-v2`) for any corrected or replacement card, and if a key may have been used before, call `get_approval` once on the returned `approval_id` to confirm its live status.
- **`options` (1–10 items, 5 buttons per Discord `ActionRow`, max 10 `actions` per option, max 32 KB per `arguments` object)**:
  - Every button on the card is an entry in `options`—there is no hardcoded Reject button. Always include a safe dismiss/reject option with `actions: []` (clicking an empty-`actions` option transitions `pending` -> `completed` immediately and disables all buttons).
  - `id`: unique lowercase slug matching `^[a-z0-9][a-z0-9_-]{0,23}$`.
  - `label`: short button label (1–80 chars).
  - `style`: `success` (green) for safe/affirmative confirm, `primary` (blurple) for standard or alternative choices, `danger` (red) for destructive/irreversible actions, `secondary` (gray, default) for dismiss/ignore (`actions: []`).
  - `summary`: concise description of what selecting that option will do.
- **`output_mode`**: optional approval-level output delivery mode (`none` | `raw` | `summarize`, defaults to `none`):
  - `none` (default): keep the card quiet and status-only—use for pure side effects (sending emails, toggling devices, mutating tasks).
  - `raw`: post redacted tool output verbatim (chunked, replying directly to the approval card) on success—use for logs or verbatim text queries.
  - `summarize`: summarize structured MCP output concisely via the LLM service and reply directly to the approval card on success (falls back to redacted raw output if summarization fails)—use for structured queries meant for humans.
- **`ttl_seconds`**: optional expiration in seconds (`0` = no expiry, max `604800` / 7 days). Set a bounded TTL (for example `3600`–`86400`) on time-sensitive actions so stale cards auto-disable.
- **No raw secrets**: Never put API keys, tokens, or credentials in `title`, `summary`, or `options`; outbound card text is redacted and cluster auth is injected host-side at execution time.

### Example `stage_approval` Call

```json
{
  "title": "Send Weekly Schedule Reminder",
  "summary": "Send the finalized reminder email to the household calendar contact.",
  "channel_id": "1234567890123456789",
  "idempotency_key": "weekly-reminder-2026-12-05",
  "ttl_seconds": 86400,
  "options": [
    {
      "id": "send",
      "label": "Send Email",
      "style": "success",
      "summary": "Send via google send_gmail_message",
      "actions": [
        {
          "server": "google",
          "tool": "send_gmail_message",
          "arguments": {
            "to": "recipient@example.com",
            "subject": "Weekly Schedule",
            "body": "Here is this week's schedule."
          }
        }
      ]
    },
    {
      "id": "dismiss",
      "label": "Dismiss",
      "style": "secondary",
      "summary": "Do nothing and close this card",
      "actions": []
    }
  ]
}
```

## 4. Post-Stage Lifecycle & Zero-Polling

- **End the turn after staging**: Once `stage_approval` succeeds, reply briefly (without duplicating the full card text) and end the turn. **Never poll `get_approval`** waiting for a click.
- **Inspecting state**: Use `get_approval` or `list_approvals` only to check past outcomes, audit results, avoid duplicating an existing pending approval, or perform a one-off live-status check on a returned `approval_id` when a reused `idempotency_key` may have returned a cached `stage_approval` response.
- **Retracting stale cards**: Call `cancel_approval` with a short `reason` if a pending approval is superseded or no longer valid before an admin clicks it.
