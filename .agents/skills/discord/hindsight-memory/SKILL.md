---
name: hindsight-memory
description: >-
  Recall, retain, and reflect over long-term agent memory using Hindsight's native MCP tools (`recall`, `retain`, `reflect`). Use on mid-turn topic pivots, explicit saves or corrections to durable facts, or when synthesizing patterns and decisions across prior sessions.
---

# Hindsight Memory Skill

Use Hindsight's native MCP tools (`recall`, `retain`, `reflect`) to read, write, and reason over long-term memory during a turn.

## Automatic Hooks vs. Manual Calls

- **Pre-turn `recall` and post-turn `retain` already run automatically via hooks.** Do not call `recall` at the start of every turn or `retain` to duplicate routine turn transcripts.
- Only call `recall` mid-turn when the task pivots to a new topic, references an entity or decision not covered by the injected context, or needs deeper historical detail.
- Only call `retain` mid-turn when explicitly asked to remember something immediately, when a durable fact or decision emerges that should be persisted right away, or when correcting stale/wrong memories.

## Core Tools

### `recall`
Search memory for relevant prior facts, preferences, decisions, and context using semantic, keyword, graph, and temporal retrieval.

- Call when pivoting topics mid-turn or investigating prior context not already injected.
- Pass a concise, descriptive `query` targeting the entity, decision, or topic.
- Verify recalled facts against live code, config, or cluster state before citing mutable system state.

### `retain`
Store durable facts, preferences, architectural decisions, or corrections into long-term memory.

- Keep content self-contained, factual, and clear (include relevant entities, dates, and context).
- **Actively correct stale or wrong memories:** When you discover that a previously recalled memory is outdated, contradicted, or wrong, call `retain` with the corrected fact and note explicitly what it supersedes instead of silently ignoring it.
- **Never store secrets:** Do not pass API keys, tokens, passwords, private keys, or raw credential payloads into `retain`.

### `reflect`
Synthesize and reason across accumulated memories rather than retrieving raw individual entries.

- Call when answering *why* a decision evolved, summarizing recurring patterns or preferences, or reconciling conflicting history over time.
- Pass a focused question or analytical prompt in `query`.

## Live Mid-Turn Thoughts

- During a turn, hooks may inject notes formatted as `Hindsight thought #N: <text>`.
- Treat `Hindsight thought #N:` notes as live context and requirements surfaced from memory based on your recent tool activity — incorporate them into your work right away rather than ignoring them.
- If a surfaced thought is outdated or contradicted by what you just verified, update memory via `retain` with the corrected fact.
