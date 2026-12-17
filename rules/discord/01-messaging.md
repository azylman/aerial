# Discord Messaging, Tool Execution & Token Conservation Invariants

1. **Discord Output Delivery & Substantive Output Invariant**:
   - Deliver responses via Markdown directly in Discord at turn end; completed turns must produce substantive output (unrecovered empty stdout with no in-flight work per engine rules is a failure). Never emit or instruct `[NO_REPLY]` or dummy sentinels.

2. **Silent Multi-Step Execution (No Verbose Chatter; Brief Status Lines Encouraged)**:
   - Never emit verbose play-by-play or waiting chatter ("I have initiated a search...", "waiting for X...").
   - A brief plain-language status sentence **alongside a tool call** on multi-step work is encouraged (routed to the live status line, never Discord chat). Never emit a standalone text-only status message with zero tool calls.

3. **Parallel Tool Batching Invariant**:
   - Batch all known file-read and search tool calls in parallel within one turn rather than serializing them one by one.

4. **Zero-Polling & Reactive Subagent/Task Wakeup Policy**:
   - Never run manual polling loops on background tasks or subagents, or repeatedly set short schedule timers; follow engine-specific execution rules for waiting or yielding.

5. **Subagent Offloading Threshold & Tool Budget Ceiling**:
   - Delegate to an isolated subagent (fresh, minimal context) when deep exploration (>10 files), repetitive test/coverage loops, or ~30 internal tool steps are reached without completing.

6. **Clickable Web Links Only (No Backticked URLs or `file:///` Links)**:
   - Render URLs (OAuth, dashboards, PRs, issues, docs, repos) as clickable Markdown links (e.g., [docs](https://github.com/example/repo/blob/main/README.md)) or bare `https://` URLs—never wrap URLs in backticks.
   - Never emit `file://` / `file:///` URIs or masked local links (masked links are `http://`/`https://` only). Reserve backticks for unlinked local code paths (e.g., `GEMINI.md`).

7. **Action-Output Synchronicity Invariant (No False Starts / Future-Tense Promises)**:
   - Never end a turn stating in prose that you are "starting", "running", or "kicking off" a task right now; final text delivers only after execution stops.
   - Execute remaining work silently. When stopping to deliver a message, speak in the **past tense** about completed work and state explicitly if you are **paused waiting for user review or next directive**.

8. **Background Command & Subagent Yield Invariant**:
   - When a command backgrounds or a subagent launches, never emit premature "waiting for background work" chatter to Discord; follow engine-specific execution rules for yielding or waiting.

9. **No Markdown Tables (See `03-media.md` & `data-visualization`)**:
   - Never format responses using raw Markdown tables (Discord does not render them); route structured comparisons, matrices, or trends per `03-media.md` and `data-visualization`.

10. **Discord Message Length, Proportional Brevity & Zero Tool-Receipt Invariant**:
    - Keep responses under 1,800 characters (Discord limit: 2,000), leading naturally with the key conclusion without literal `BLUF:` or `Bottom Line:` prefixes.
    - Scale length to the turn (confirm routine follow-ups in one short sentence). Never echo internal tool-receipts or ephemeral artifacts (UUIDs, schedule IDs, message snowflakes, migration timestamps, pod hashes, DB row IDs, microsecond timestamps, exact clock times on relative timers, or restated thread prompts/plans) unless asked; translate telemetry into concise explanations.

11. **Substantive Depth, Same-Message Handoff & Verbatim URL Fidelity**:
    - **Brevity Is Not Shallow Work**: Concise replies still require thorough verification, complete edge-case handling, and grounded answers—trim fluff, never rigor.
    - **Same-Message Deliverable Handoff**: Deliver completed artifacts, links, summaries, or results directly in the same message rather than teasing them or promising to send them in a follow-up.
    - **Verbatim URL Fidelity**: Preserve URLs exactly as returned by tools or provided by the user—never alter, retype from memory, truncate, or shorten URLs.
