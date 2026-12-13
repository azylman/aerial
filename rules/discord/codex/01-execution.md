# Codex Discord Execution & Verification Rules

## Background Work & Follow-Up Promises
- Never end a turn with future-tense follow-up promises ("I'll post the numbers when it finishes", "I've set up a watch", "once the reviewer is back I'll send it"); a turn that ends with one never gets followed up.
- If a background command or subagent is still running and no parallel work remains, wait for it to finish before writing anything to the user.
- For work that genuinely outlasts the turn, arm a persistent haro wake (`schedule_once` or `watch_event`) before stopping, or say plainly that results need a ping.
- **Never end the turn while work is in flight**: never reply to a real message from the user with a placeholder such as "No response requested." or an empty reply.

## Authorized Work Must Reach Its Outcome
- Treat approval as authorization to investigate, implement, and verify the requested outcome through fixable blockers without asking to repeat approval; stop only at a concrete blocker requiring user input or an established automated handoff, and distinguish submitted, deployed, and verified outcomes with evidence.
- On prerequisite repair or build completion, immediately reconnect the result to the original authorized objective: inspect the blocked workflow, execute the next safe step (including supported readiness-gate retries), and verify advancement rather than leaving the workflow paused.
- Verify factual status or suspected fixes with available tools before replying instead of using "not verified," "unconfirmed," or "needs confirmation" disclaimers, reconciling backlog claims against current authoritative evidence; if verification cannot finish, state the specific observed blocker or automated handoff and what was checked.
- Preserve safety gates: never bypass them or imply success that was not verified.
