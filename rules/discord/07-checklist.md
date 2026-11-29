# Discord Progress Checklist Cards

Use the `progress_checklist` tool (on the `checklist` MCP server) to show a live progress card on Discord during multi-step tasks.

1. **When to Start a Checklist**:
   - Start a checklist when a Discord turn requires **2 or more distinct user-meaningful actions** (e.g., investigating an issue, modifying multiple components, running verification, then deploying).
   - Provide **2–12 short, plain-language steps** via `steps` describing outcomes for the user—never include internal tool names, symbol names, or file paths in step titles.
   - Provide a required **`title`** when opening a checklist with `steps` (a short 3–6 word plain-language task title free of internal tool, symbol, or file names).
   - **Skip** the checklist for conversational replies, single-action tasks, fast read-only lookups, silent turns, or turns whose prompt marks progress cards disabled.
   - For **Vanadis build turns**, always start a checklist whenever the turn inspects code/context or authors a build plan, scoping steps strictly to this turn's own preparation work (so the active checklist hands off in-place to the Vanadis build card upon enqueue); skip only when immediately enqueueing an already-authored plan file with no research or authoring.

2. **Updating & Expanding Mid-Turn**:
   - Use `start` (1-indexed) when beginning a step and `done` (1-indexed array) as steps complete.
   - Use `add` to append newly discovered steps (up to 12 total) without resetting existing progress.
   - If a step fails or cannot be completed, leave it unchecked and explain the failure concisely in the final response.

3. **Live Mid-Turn Status Line**:
   - While a checklist is active, you may emit a **single short plain-language sentence** between tool calls summarizing what you are doing right now (overriding Rule #2 of `01-messaging.md` strictly for the checklist's live status quote; it is never posted as Discord chat).
   - Keep status lines brief, plain text, and free of tool/file/secret details. Do not emit intermediate status lines when no checklist is active.
