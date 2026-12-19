---
name: self-improvement
description: Complexity Tiers 0-3, multi-agent review panel orchestration, user-visible plan contracts, Tier 3 human checkpoints, and Dynamic Scope Re-Tiering across Aerial repositories.
---

# Aerial Self-Improvement & Tiered Engineering Workflow

Universal coding, testing, verification, scratch workspace (`scripts/aerial-pr.sh`), and Vanadis routing invariants live in `rules/discord/04-engineering.md` and `rules/discord/06-architecture.md`. This skill defines the **Complexity Tiers (0–3)**, **Multi-Agent Review Panel**, **User-Visible Plan Contracts**, and **Dynamic Scope Re-Tiering**.

## Companion Skills (Load Only When Needed)
- **Go & Declarative SQL/Atlas Migrations**: [`../writing-go/SKILL.md`](../writing-go/SKILL.md)
- **Vanadis Multi-Chunk Build Orchestration & Graph Authoring**: [`../vanadis-build-orchestration/SKILL.md`](../vanadis-build-orchestration/SKILL.md)
- **Event-Driven CI & RoboRev Remediation**: [`../ci-remediation/SKILL.md`](../ci-remediation/SKILL.md)
- **Resilient System Design (Restate & NATS JetStream)**: [`../system-design-resilience/SKILL.md`](../system-design-resilience/SKILL.md)
- **Web Frontends & Go-Embedded UIs**: [`../frontend-design/SKILL.md`](../frontend-design/SKILL.md)

---

## 1. Complexity Tiers & Review Matrix

Scale review rigor and subagent orchestration dynamically by blast radius:

- **Tier 0 (≤ 5 LOC, single-line changes, config tweaks, doc typos)**:
  - **Review Overhead**: None. Execute inline and submit per `rules/discord/04-engineering.md`.
  - **Negative Scope Blacklist**: Strictly forbidden for SQL/database schemas, security/auth primitives, concurrency/mutex logic, Kubernetes/Docker topology, or core queue/runner/Restate execution loops (auto-escalates to Tier 1+).

- **Tier 1 (< 50 LOC, targeted bugfixes & test additions)**:
  - **Review Overhead**: None (plan and diff review subagents bypassed).
  - **Execution**: Route through Vanadis (`vanadis` MCP `create_build`) by default per `rules/discord/04-engineering.md`.

- **Tier 2 (50–200 LOC, multi-PR/cross-repo rollouts, standard features & multi-package refactors)**:
  - **Plan Review**: 4-discipline multi-agent review panel in a single isolated subagent (~45s).
  - **Execution**: Enqueue multi-PR/cross-repo plans via `vanadis` MCP `create_build`, or execute single-PR plans autonomously with a Consolidated Devil's Advocate diff review (~30s) before submission.

- **Tier 3 (> 200 LOC, core architecture, core queue/runner/Restate execution, database migrations, breaking changes)**:
  - **Triggers**:
    - Cumulative diff **> 200 LOC** (additions + deletions).
    - Touches to **core queue and Restate execution** (`services/eri/pkg/queue`, `services/eri-restate`, `WorkerPool`, Restate session coordinators, worker turn loops, burst scheduling).
    - Touches to **core runner logic and turn resolution** (`services/eri/pkg/runner`, streaming daemons, process pools, turn sinks/resolvers).
    - Database schema migrations (`schema.sql`, SQL migrations) or service topology changes (`k8s/*.yaml`, Dockerfiles).
    - Cross-cutting architectural overhauls or breaking API changes.
  - **Plan Review**: 4-discipline multi-agent review panel in a single isolated subagent (~45s).
  - **Human Checkpoint**: **MANDATORY HUMAN REVIEW CHECKPOINT (STOP)**—synthesize panel findings and wait for explicit user approval before writing code or enqueueing a Vanadis build.
  - **Execution**: Once approved, enqueue multi-PR/multi-chunk plans via `vanadis` MCP `create_build` (default), or execute single-PR changes with a full 4-discipline multi-agent review panel diff audit before submission.

### Review Panel Composition & Subagent Execution Invariants
- **4 Disciplines**: 3 domain specialists dynamically tailored to the change (e.g., Systems/Concurrency, Architecture, Security, Data Integrity, or PWA/Frontend when user-facing UI is touched) + 1 mandatory Adversarial Devil's Advocate.
- **Restate & Vanadis Audit References**: For plans or diffs touching Restate services, Virtual Objects, or durable workflows (`github.com/restatedev/sdk-go`), audit against [`../system-design-resilience/references/restate-workflows.md`](../system-design-resilience/references/restate-workflows.md). For Tier 2/3 Vanadis build plans, audit dependency-graph disjointness, non-mutating pre-cutover action gates, in-flight control-plane continuity, and Phase 1 seam isolation against [`../vanadis-build-orchestration/SKILL.md`](../vanadis-build-orchestration/SKILL.md).
- **Frontend & Shared Manifest Audits**: Planners and Tier 2/3 review panels must load [`../frontend-design/SKILL.md`](../frontend-design/SKILL.md) whenever a plan creates or modifies any web UI (including Go-embedded UIs) and audit shared `k8s/*.yaml` `NodePort` / port-collision and routing blast radius on production clusters.
- **Single Consolidated Subagent**: Always run the multi-agent review panel inside a **single `research` subagent** (`role: "PlanAndDiffReviewer"`, `TypeName: "research"`). Never spawn multiple parallel review subagents.

---

## 2. Plan Contract, Checkpoints & Dynamic Scope Re-Tiering

### Plan Audit, User-Visible Plan Contract & Tier 3 Checkpoint
- Run the Tier 2/3 multi-agent plan review subagent and fold valid objections into the plan.
- **User-visible plan contract**: Substantial builds require a concise user-facing explanation of intended behavior, affected components, chunk order and dependencies, material risks, validation criteria, and review findings that changed the design (when applicable). Explain consequential choices as **problem -> decision -> observable effect**. Worker instructions and build JSON do not substitute for this deliverable.
- Judge substance by behavior, dependencies, and risk, not only LOC or tier: consequential Tier 1 changes need this explanation; routine tweaks stay brief. An already-presented approved plan suffices unless materially changed.
- **Delivery**: Present the explanation before enqueue where the transport supports it. On final-only transports, prepare it before enqueue and include it in the same final handoff; do not claim pre-execution visibility or introduce an extra checkpoint. This delivery branch does not apply to Tier 3 approval.
- For **Tier 3**, **STOP** and present the plan and review synthesis to the user and receive explicit approval before writing code or enqueueing the Vanadis build. A final handoff cannot substitute for prior presentation and approval. (Tiers 0–2 proceed directly to execution.)

### Execution
- Apply the plan contract and all applicable approval gates before enqueueing a Vanadis build (per `rules/discord/04-engineering.md` and `vanadis-build-orchestration/SKILL.md`) or implementing a single PR (strict TDD decomposed into ~15-minute discrete tasks).

### Dynamic Scope Reconciliation & Post-Implementation Re-Tiering Gate
*MANDATORY: Never submit a PR based solely on upfront tier estimates.*
- **Material replanning**: When scope or design materially changes, revise the user-facing explanation with why it changed, the resulting behavior and affected components, revised chunk order/dependencies, new risks or gates, validation criteria, and review findings that changed the design (using the delivery branch above). Prior authorization permits continued work within its scope but never waives an applicable Tier 3 escalation or approval gate; routine adjustments remain brief.
1. Run `git diff --stat` (or `git diff HEAD~1..HEAD --stat`) immediately after implementation.
2. Reconcile actual diff metrics against the initial tier:
   - **Tier 0 -> Tier 1/2**: Diff > 5 LOC escalates to Tier 1 (> 50 LOC to Tier 2).
   - **Tier 1 -> Tier 2/3**: Diff > 50 LOC escalates to Tier 2 (requires Devil's Advocate diff audit).
   - **Auto-Escalation to Tier 3**: If cumulative diff exceeds **200 LOC** OR touches **core queue/Restate execution** (`services/eri/pkg/queue`, `services/eri-restate`), **core runner logic** (`services/eri/pkg/runner`), or **database schemas**:
     - Run the full 4-discipline **multi-agent review panel** diff review subagent.
     - **MANDATORY HUMAN ESCALATION CHECKPOINT (STOP BEFORE AUTO-MERGE)**: Do NOT submit with auto-merge armed. Pause, report the scope escalation and diff metrics with the panel's review synthesis, and await explicit user authorization.
3. After passing the diff audit for the final escalated tier, verify and submit per `rules/discord/04-engineering.md` (and `writing-go` coverage gates for Go changes).
