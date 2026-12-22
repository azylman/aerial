---
name: action-approvals
description: Use when staging deterministic, one-click Discord action approval cards, choosing between staged approvals and plain-text confirmation, or inspecting and cancelling pending or scheduled approvals via the approvals MCP server (stage_approval, get_approval, list_approvals, cancel_approval).
---

# Deterministic Action Approvals

Stage side-effecting MCP calls as one-click Discord approval cards so an admin can approve, choose among alternatives, or dismiss them with zero LLM involvement at execution time.

## 1. When to Stage vs. Ask in Plain Text

- **Default to staging a `stage_approval` card** whenever proposing a concrete ready-to-run Vanadis build, side-effecting Streamable HTTP MCP call (for example: sending emails or SMS, mutating calendar events or tasks, changing smart-home state, or enqueueing builds), or multi-option next-step decision that needs an admin's go-ahead in Discord, so the action item on the admin is immediately visible and one-click actionable rather than asking in plain text.
  - Use `actions` (with optional `wake_prompt`) for concrete, ready-to-run MCP calls (including pre-authored `vanadis` `create_build` payloads) so clicking executes deterministically with zero extra LLM turn.
  - Use `actions: []` + `wake_prompt` for open-ended forks or multi-option decisions that need Aerial to inspect, plan, or author work after the admin clicks (waking `ThreadSession` in the active thread with the chosen direction).
  - Keep `actions: []` with no `wake_prompt` for pure Dismiss/Reject buttons.
- **Do not stage an approval card** for:
  - Read-only lookups or routine actions the user explicitly instructed you to run immediately.
  - Live browser automation (`kernel-mcp`), where DOM, session, or checkout state can drift between staging and click.
  - Multi-step writes whose later arguments depend on unknown outputs from earlier writes (resolve read-only IDs before staging; if an intermediate write output is required, handle it in a normal turn or stage a single build workflow).
  - Nested `approvals` or `checklist` calls (blocked by `ServerPolicy`).
  - FYI-only alerts (routine login/OAuth security notifications or informational updates with no concrete outbound action) — post them as plain FYIs instead.
  - Non-admin users in shared channels: button clicks are gated to `admin_users`, so never stage a card expecting a non-admin to click it.

## 2. Pre-Stage Preparation (Zero-LLM Execution Guarantee)

`ApprovalExecutor` executes each staged `actions[]` entry verbatim on click with no LLM recovery.

1. **Inspect target tool schemas first**: Read `<appDataDir>/mcp/<server>/<tool>.json` before calling `stage_approval` so `server`, `tool`, and every key/type in `arguments` match the live MCP contract.
2. **Pre-fetch required IDs**: Run any read-only lookups needed to resolve entity IDs, calendar IDs, or resource names before staging so `arguments` is completely self-contained.
3. **Respect `ServerPolicy`**: Only Streamable HTTP MCP servers and tools allowed for Discord turns are accepted (validated at both stage and execute time).

## 3. Authoring `stage_approval` Payloads

- **`channel_id` (required)**: Pass the active `thread_id` when inside a Discord thread so the card posts inline; otherwise pass the channel's `channel_id`.
- **`summary` (required for clear card review; up to 2,000 chars)**: Discord approval cards render only the top-level `title`, top-level `summary`, and button `label`s — `options[].summary` is metadata-only and is NOT rendered on Discord. Whenever options represent concrete proposals, drafts, outbound messages, or distinct actions, the top-level `summary` MUST include the exact proposed text or concrete action details for every non-dismiss option, keyed by its button `label`, so the admin can read every proposal directly on the card before clicking.
- **`idempotency_key` (required on scheduled/heartbeat/event-watch turns; set on the first call whenever retries are possible)**: Pass a deterministic key (for example, `daily-digest-2026-12-05`) on the initial `stage_approval` call and reuse it unchanged on same-payload retries so duplicate wakes or retries map to the same `approval_id` instead of posting duplicate cards (omitting it on the first call generates a random UUID, so adding a key only on retry will not deduplicate). A reused key never posts a replacement card and ignores the new payload; within Restate's idempotency retention window, it may also return a cached copy of the original `pending` response even after the approval was `cancelled`, `expired`, or `completed`, so the returned `status` does not guarantee current state. Always use a new key (for example, with a revision suffix like `-v2`) for any corrected or replacement card, and if a key may have been used before, call `get_approval` once on the returned `approval_id` to confirm its live status.
- **`options` (1–10 items, 5 buttons per Discord `ActionRow`, max 10 `actions` per option, max 64 KB per `arguments` object)**:
  - Every button on the card is an entry in `options`—there is no hardcoded Reject button. Always include a safe dismiss/reject option with `actions: []` and no `wake_prompt` (clicking an empty-`actions` option without `wake_prompt` transitions `pending` -> `completed` quietly and disables all buttons).
  - **Concrete options only (no vague catch-all buttons)**: Never use generic buttons like `Resolve Overlap`, `Fix Conflict`, or `Handle It`. Propose each concrete resolution as its own button (e.g., `Reschedule Meeting A`, `Skip This Occurrence`, `Remove Event`) using deterministic `actions` where arguments are known or `actions: []` + `wake_prompt` when follow-up inspection is needed.
  - `id`: unique lowercase slug matching `^[a-z0-9][a-z0-9_-]{0,23}$`.
  - `label`: short button label (1–80 chars).
  - `style`: `primary` (blurple + emerald checkmark) for the **single recommended affirmative option** (use on at most one button per card so the recommended pick stands out cleanly), `success` (neutral gray + emerald checkmark) for alternate/secondary affirmative choices, `danger` (neutral gray + ruby X) for destructive/irreversible actions, `secondary` (neutral gray, default; dismiss/cancel options with `actions: []` receive a charcoal dash) for dismiss/ignore or neutral choices.
  - `summary`: metadata-only description of what selecting that option will do (stored for audit/inspection, not rendered on Discord, and never a substitute for the top-level `summary`).
  - `wake_prompt`: optional follow-up prompt (up to 4,000 chars) that wakes `ThreadSession` in the active thread after the option is clicked:
    - Pair with `actions` when a deterministic MCP call should also trigger a follow-up agent turn after execution.
    - Pair with `actions: []` for open-ended forks or multi-option decisions where clicking should wake Aerial to inspect, plan, or author work in the chosen direction.
    - Omit on pure Dismiss/Reject options (`actions: []`).
  - `delay_seconds`: optional execution delay in seconds (`1`–`604800` / 7 days; omitted or `0` executes immediately). When positive, clicking transitions the approval to `scheduled` with a live Discord countdown (`Scheduled for <t:...:R>`) and fires the option's `actions` or `wake_prompt` durably after the delay elapses. Cannot be set on pure Dismiss/Reject options (empty `actions` and no `wake_prompt`).
- **`output_mode`**: optional approval-level output delivery mode (`none` | `raw` | `summarize`, defaults to `none`):
  - `none` (default): keep the card quiet and status-only—use for pure side effects (sending emails, toggling devices, mutating tasks).
  - `raw`: post redacted tool output verbatim (chunked, replying directly to the approval card) on success—use for logs or verbatim text queries.
  - `summarize`: summarize structured MCP output concisely via the LLM service and reply directly to the approval card on success (falls back to redacted raw output if summarization fails)—use for structured queries meant for humans.
- **`ttl_seconds`**: optional expiration in seconds (max `604800` / 7 days; negative values and values above `604800` are rejected). Always set `ttl_seconds` explicitly (for example `86400` / 24h for standard approvals, or `14400`–`21600` / 4–6h for ephemeral social replies) so unanswered drafts auto-expire quietly; omitting it defaults to `86400` (24h) once the parallel `default-approval-ttl` change lands (previously no expiry).
- **No raw secrets**: Never put API keys, tokens, or credentials in `title`, `summary`, or `options`; outbound card text is redacted and cluster auth is injected host-side at execution time.

### Example `stage_approval` Call

```json
{
  "title": "Send Weekly Schedule Reminder",
  "summary": "**Send Email**\n- **To:** `recipient@example.com`\n- **Subject:** Weekly Schedule\n- **Body:** Here is this week's schedule.",
  "channel_id": "1234567890123456789",
  "idempotency_key": "weekly-reminder-2026-12-05",
  "ttl_seconds": 86400,
  "options": [
    {
      "id": "send",
      "label": "Send Email",
      "style": "primary",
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

- **End the turn after staging**: Once `stage_approval` succeeds, reply briefly (without duplicating the full card text, which relies on the card's top-level `summary` already displaying the full concrete proposals) and end the turn. **Never poll `get_approval`** waiting for a click.
- **Inspecting state**: Use `get_approval` or `list_approvals` only to check past outcomes, audit results, avoid duplicating an existing pending approval, or perform a one-off live-status check on a returned `approval_id` when a reused `idempotency_key` may have returned a cached `stage_approval` response.
- **Retracting stale or scheduled cards**: Call `cancel_approval` with a short `reason` if a `pending` approval is superseded before an admin clicks it, or to abort a `scheduled` delayed approval before its timer fires.
- **Post-Approval Drift Guard**: If price, terms, recipient, quantities, or target state drift after staging an approval card, immediately call `cancel_approval` on the stale card and re-stage a fresh card with a new `idempotency_key` (e.g. `-v2`) rather than allowing stale frozen arguments to execute.
- **Uncertain-Write Verification**: If a side-effecting tool call (staged or direct) times out or returns an ambiguous transport/server error, inspect live target state first (e.g., sent mail, calendar events, order history, or cluster objects) before retrying or re-staging so you never duplicate an external write.
