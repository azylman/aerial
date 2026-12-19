---
name: vanadis-build-orchestration
description: "TRIGGER — read FIRST when authoring, designing, reviewing, modifying, or auditing any multi-chunk build plan, plan.json, dependency graph, 4-phase cutover, cross-repository rollout, or Vanadis build (create_build, append_chunk, update_chunk, remove_chunk, update_build, cancel_build, retry_chunk, retry_action_chunk) — load this skill and its authoring reference before writing plan.json or enqueueing chunks, even if you have already started exploring the workspace."
---

# Vanadis Multi-Chunk Build Orchestration

For the full `plan.json` schema, 4-phase cutover sequencing, planner/worker boundaries, and per-chunk `effort` routing, read [`references/vanadis-build-authoring.md`](references/vanadis-build-authoring.md).

## 1. Build Lifecycle & Operational Guidance

- **Assessing Multi-Chunk Scope**: Use Vanadis (`vanadis` MCP `create_build`) for Tier 1 bugfixes/features and any rollout requiring ≥ 2 PRs across repositories (`azylman/aerial`, `azylman/aerial-config`, `azylman/mirrormere`, `azylman/aerial-sidecars`) or explicit `depends_on` dependency graph fan-out in one repo. Multiple Vanadis builds run concurrently in parallel—enqueue independent builds immediately without waiting for in-flight builds to finish.
- **Out-of-Scope Findings via Docket**: When execution uncovers unrelated tech debt, deferred follow-ups, or multi-stage epics outside the current build's concern, record them in Docket (`docket-mcp`: `create`, `link`, `comment`) rather than expanding active chunk scope.
- **Fulfilling Chunks via Manual PRs**: Attach a scratch PR to a specific Vanadis chunk with:
  ```bash
  /share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "<commit_msg>" --vanadis-chunk <chunk-id>
  ```
- **Modifying Active Builds vs. Cancelling**:
  - Amend active builds immediately when scope changes using `vanadis` MCP tools (`update_chunk`, `append_chunk`, `remove_chunk`, `update_build`) on pending chunks while safe executing chunks continue.
  - Retry failed PR or action chunks in place via `retry_chunk` or `retry_action_chunk` (allowed while sibling branches continue running).
  - Reserve `cancel_build` for explicit user requests or concrete risk that cannot be addressed through pending/corrective chunks.

## 2. Mandatory Plan Audit Rules (Dependency Graph, Cutover & Continuity)

During Tier 2/3 plan audits, the Devil's Advocate and Architecture reviewers MUST verify the following invariants across every proposed Vanadis build plan:

1. **Parallel-First Graph Decomposition & Same-Repo PR Disjointness**:
   - (a) Verify every chunk explicitly declares a `depends_on` array (`[]` for root chunks).
   - (b) Verify concurrent `"mode": "pr"` chunks targeting the same `repo` (where neither is an ancestor of the other in `depends_on`) declare non-empty, disjoint `target_files`. Flag any overlapping file targets as fatal merge-conflict risks.
   - (c) Flag unnecessary sequential `depends_on` edges whenever chunk B lists chunk A in `depends_on` without a concrete compile, schema, or live-runtime dependency (e.g. independent cross-repo changes, Phase 1 dark-launch chunks across repos, or disjoint same-repo service chunks after a shared contract chunk).
2. **Non-Mutating Pre-Cutover Action Gate**:
   - Any multi-chunk migration or cutover plan that flips live entrypoints, replaces queue consumers, or purges legacy paths includes a preceding `"mode": "action"` readiness gate chunk.
   - Action chunks must adhere strictly to the **Hermeticity Boundary**: live operational probes must be read-only / non-mutating (health checks, `/deployments` inspection, `400 Bad Request` validation rejection tests) and NEVER inject synthetic builds, fake PR numbers (e.g. `999901`), or synthetic NATS events into production services.
3. **In-Flight Control-Plane Continuity**:
   - Any plan modifying `vanadis`, `synapse`, `eri`, `haro`, or `nats` preserves compatibility and fallback paths for already-running builds initiated under the prior state so active builds never strand themselves mid-flight.
4. **Phase 1 Seam Isolation (Zero Half-Wired Callers)**:
   - Phase 1 (additive/dark-launch) chunks in multi-chunk builds register and unit-test new components without partially wiring existing caller entrypoints when downstream lifecycle events are deferred to Phase 3; reject any plan that splits caller entrypoint wiring across Phase 1 and Phase 3.

## 3. Pre-Finish Completion Gate (plan.json)

Before finishing a `plan.json` or enqueueing a build, verify every item:

- **Top-Level Shape**: `title` (5–7 words), `tier`, `objective`, `shared_context`, and non-empty `chunks`.
- **Required Chunk Fields**: Every chunk sets explicit `mode` (`"pr"` or `"action"`), `effort` (`"low"` or `"medium"`), explicit `depends_on` array (`[]` for roots), non-empty `instructions`, and zero `acceptance_criteria`.
- **PR Chunk Contract**: `"pr"` chunks declare non-empty `repo`, `target_files`, and `target_symbols`; concurrent same-repo `"pr"` chunks have strictly disjoint `target_files`.
- **Action Chunk Contract**: `"action"` chunks declare empty `repo` (`""`), empty `target_files` (`[]`), and empty `target_symbols` (`[]`), use read-only non-mutating probes (never inject synthetic builds/PRs or launch detached jobs), and omit blanket "Must Not Change" edit bans.
- **Cutover & Continuity**: Multi-phase cutovers follow `pr -> action -> pr -> action` with Phase 1 seam isolation (no caller entrypoint edits before the pre-cutover gate) and in-flight control-plane continuity.
- **Instruction Hygiene**: Zero hardcoded line ranges, zero full-function code dumps, and zero subagent-spawning, escape-hatch, or mechanical stop-gate instructions.
