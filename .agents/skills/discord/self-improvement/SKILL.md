---
name: self-improvement
description: Complexity Tiers 0-3, multi-agent review panel orchestration, user-visible plan contracts, Tier 3 human checkpoints, and Dynamic Scope Re-Tiering across Aerial repositories.
---

# Aerial Self-Improvement & Tiered Engineering Workflow

Universal coding, testing, scratch workspace (`scripts/aerial-pr.sh init/submit`), and repository topology invariants are always loaded via `rules/discord/04-engineering.md` and `rules/discord/06-architecture.md`. This skill defines the **Complexity Tiers (0–3)**, **Multi-Agent Review Panel**, **User-Visible Plan Contracts**, and **Dynamic Scope Re-Tiering**.

## Companion Skills (Load Only When Needed)
- **Go & Declarative SQL/Atlas Migrations**: [`../writing-go/SKILL.md`](../writing-go/SKILL.md)
- **Vanadis Multi-Chunk Build Orchestration & DAG Authoring**: [`../vanadis-build-orchestration/SKILL.md`](../vanadis-build-orchestration/SKILL.md)
- **Event-Driven CI & RoboRev Remediation**: [`../ci-remediation/SKILL.md`](../ci-remediation/SKILL.md)
- **Resilient System Design (Restate & NATS JetStream)**: [`../system-design-resilience/SKILL.md`](../system-design-resilience/SKILL.md)

---

## 1. Complexity Tiers & Review Matrix

Scale review rigor and subagent orchestration dynamically by blast radius:

- **Tier 0 (≤ 5 LOC, single-line changes, config tweaks, doc typos)**:
  - **Review Overhead**: None. Execute inline, verify with `./scripts/verify.sh --staged`, and submit via `scripts/aerial-pr.sh submit`.
  - **Negative Scope Blacklist**: Strictly forbidden for SQL/database schemas, security/auth primitives, concurrency/mutex logic, Kubernetes/Docker topology, or core queue/runner loops (auto-escalates to Tier 1+).

- **Tier 1 (< 50 LOC, targeted bugfixes & test additions)**:
  - **Review Overhead**: None (plan and diff review subagents bypassed).
  - **Execution**: Routed through Vanadis single-chunk builds (`vanadis` MCP `create_build`) by default to keep the primary channel daemon and root transcript featherweight. Verify via targeted package unit tests and `./scripts/verify.sh --staged`.

- **Tier 2 (50–200 LOC, multi-PR/cross-repo rollouts, standard features & multi-package refactors)**:
  - **Plan Review**: The multi-agent review panel audits the plan in a single isolated subagent across 4 disciplines (~45s).
  - **Execution**:
    - **Multi-PR / Cross-Repo Plans (≥ 2 PRs)**: Enqueue as a single multi-chunk Vanadis build via `vanadis` MCP `create_build` (see [`../vanadis-build-orchestration/references/vanadis-build-authoring.md`](../vanadis-build-orchestration/references/vanadis-build-authoring.md)).
    - **Single-PR Plans (1 PR in 1 repo)**: Continuous autonomous execution inline or via scoped implementation subagents, followed by Consolidated Devil's Advocate diff review (~30s) before `scripts/aerial-pr.sh submit`.

- **Tier 3 (> 200 LOC, core architecture, core queue/runner logic, database migrations, breaking changes)**:
  - **Triggers**:
    - Cumulative diff **> 200 LOC** (additions + deletions).
    - Touches to **core queue logic** (`services/eri/pkg/queue`, `WorkerPool`, worker turn loops, burst scheduling).
    - Touches to **core runner logic and turn resolution** (`services/eri/pkg/runner`, streaming daemons, process pools, turn sinks/resolvers).
    - Database schema migrations (`schema.sql`, SQL migrations) or service topology changes (`k8s/*.yaml`, Dockerfiles).
    - Cross-cutting architectural overhauls or breaking API changes.
  - **Plan Review**: The multi-agent review panel audits the plan in an isolated subagent across 4 disciplines (~45s).
  - **Human Checkpoint**: **MANDATORY HUMAN REVIEW CHECKPOINT (STOP)**—synthesize panel findings and wait for explicit user approval before touching code or enqueueing a Vanadis build.
  - **Execution**: Once approved, enqueue multi-PR/multi-chunk plans via `vanadis` MCP `create_build` (default), or execute single-PR changes with a full 4-discipline multi-agent review panel diff audit before `scripts/aerial-pr.sh submit`.

### Review Panel Composition & Subagent Execution Invariants
- **The Multi-Agent Review Panel (4 Disciplines)**: 3 domain specialists dynamically tailored to the change (e.g., Systems/Concurrency, Architecture, Security, Data Integrity, or PWA/Frontend when user-facing UI is touched) + 1 mandatory Adversarial Devil's Advocate. For plans or diffs touching Restate services, Virtual Objects, or durable workflows (`github.com/restatedev/sdk-go`), the Systems/Concurrency and Devil's Advocate reviewers must audit against [`../system-design-resilience/references/restate-workflows.md`](../system-design-resilience/references/restate-workflows.md) (enforcing dedicated `*-restate` `RestateDeployment` worker service separation vs in-process `:9080` Restate servers, zero pre-ingress Postgres state tracking, RunContext isolation, replay determinism, non-blocking exclusive lock hygiene, and recoverable pause state invariants).
- **Vanadis DAG, Cutover & Continuity Audits**: For Tier 2/3 plans proposing a Vanadis build, the Devil's Advocate and Architecture reviewers must also audit against the mandatory DAG disjointness, non-mutating pre-cutover action gate, in-flight control-plane continuity, and Phase 1 seam isolation rules in [`../vanadis-build-orchestration/SKILL.md`](../vanadis-build-orchestration/SKILL.md).
- **Single Consolidated Review Subagent**: Always run the multi-agent review panel inside a **single `research` subagent** (`role: "PlanAndDiffReviewer"`, `TypeName: "research"`). Never spawn multiple parallel review subagents or emit intermediate waiting prose while a subagent is running. Once parallel work is complete, stop calling tools with empty text so `agy` suspends until the reactive `<SYSTEM_MESSAGE>` wakeup arrives (never busy-poll `manage_subagents list` or read a running subagent's `transcript.jsonl` to check status).

---

## 2. Execution Stages & Dynamic Scope Re-Tiering

### Stage 1: Specification & Execution Routing (Vanadis Build vs. Single-PR)
1. **Multi-PR / Cross-Repo / Sequential Plans (≥ 2 PRs — Default to Vanadis)**:
   - Whenever a rollout requires ≥ 2 PRs (across `aerial`, `aerial-config`, `mirrormere`, or `aerial-sidecars`, including Two-Step Feature Rule changes, or multiple sequential chunks in one repo), load [`../vanadis-build-orchestration/references/vanadis-build-authoring.md`](../vanadis-build-orchestration/references/vanadis-build-authoring.md), batch-read the target files once up front, and design a single multi-chunk Vanadis build plan (`plan.json` with per-chunk `"mode"` and `"repo"` fields). Never propose or execute manual turn-by-turn *"Step 1 PR now, then wait for deploy to run Step 2"* loops. Build-level `"repo"` is removed; chunks support `"mode": "pr"` (default, requires non-empty chunk `"repo"`) and `"mode": "action"` (operational chunks with empty `"repo"` and harness-driven completion).
2. **Single-PR Plans (1 PR in 1 repo)**:
   - Initialize the scratch workspace via `/share/aerial/scripts/aerial-pr.sh init [repo]` and decompose Tier 2/3 work into discrete, self-contained tasks sized to **~15 minutes** (1 failing test + minimal implementation + local verification + atomic commit).

### Stage 2–3: Plan Audit & Tier 3 Checkpoint
- Run the Tier 2/3 multi-agent plan review subagent and fold valid objections into the plan.
- **User-visible plan contract**: Substantial builds require a concise user-facing explanation of intended behavior, affected components, chunk order and dependencies, material risks, validation criteria, and review findings that changed the design (when applicable). Explain consequential choices as **problem -> decision -> observable effect**. Worker instructions and build JSON do not substitute for this deliverable.
- Judge substance by behavior, dependencies, and risk, not only LOC or tier: consequential Tier 1 changes need this explanation; routine tweaks stay brief. An already-presented approved plan suffices unless materially changed.
- **Delivery**: Present the explanation before enqueue where the transport supports it. On final-only transports, prepare it before enqueue and include it in the same final handoff; do not claim pre-execution visibility or introduce an extra checkpoint. This delivery branch does not apply to Tier 3 approval.
- For **Tier 3**, **STOP** and actually present the plan and review synthesis to the user and receive explicit approval before writing code or enqueueing the Vanadis build. A final handoff cannot substitute for prior presentation and approval. (Tiers 0–2 proceed immediately to Stage 4.)

### Stage 4: Enqueue Vanadis Build (≥ 2 PRs) or Autonomous Implementation (Single PR)
- Apply the Stage 2–3 user-visible plan contract and delivery branch before enqueue or implementation; preserve all applicable approval gates.
- **If ≥ 2 PRs / Multi-Chunk**: Enqueue the build directly via the `vanadis` MCP `create_build` tool and terminate the turn immediately (`"turn_action": "end_turn"`).
- **If Single PR**: Follow strict TDD (write failing test -> confirm RED -> write minimal code -> verify GREEN with targeted Bazel tests `bazel test //<pkg>:all` or `go test -race` -> refactor), dispatching scoped subagents per ~15-minute task if needed.

### Stage 5: Dynamic Scope Reconciliation & Post-Implementation Re-Tiering Gate
*MANDATORY: Never submit a PR based solely on upfront tier estimates.*
- **Material replanning**: When scope or design materially changes, revise the user-facing explanation with why it changed, the resulting behavior and affected components, revised chunk order/dependencies, new risks or gates, validation criteria, and review findings that changed the design. Use the Stage 2–3 delivery branch. Prior authorization permits continued work within its scope but never waives an applicable Tier 3 escalation or approval gate; routine adjustments remain brief.
1. Run `git diff --stat` (or `git diff HEAD~1..HEAD --stat`) immediately after implementation.
2. Reconcile actual diff metrics against the initial tier:
   - **Tier 0 -> Tier 1/2**: Diff > 5 LOC escalates to Tier 1 (> 50 LOC to Tier 2).
   - **Tier 1 -> Tier 2/3**: Diff > 50 LOC escalates to Tier 2 (requires Devil's Advocate diff audit).
   - **Auto-Escalation to Tier 3**: If cumulative diff exceeds **200 LOC** OR touches **core queue logic** (`services/eri/pkg/queue`), **core runner logic** (`services/eri/pkg/runner`), or **database schemas**:
     - Run the full 4-discipline **multi-agent review panel** diff review subagent.
     - **MANDATORY HUMAN ESCALATION CHECKPOINT (STOP BEFORE AUTO-MERGE)**: Do NOT submit with auto-merge armed. Pause, report the scope escalation and diff metrics to Discord with the panel's review synthesis, and await explicit user authorization.

### Stage 6–7: Pre-Flight Verification & Asynchronous PR Submission
1. Run `./scripts/verify.sh --staged` (which checks the committed `BUILD.bazel` files with `gazelle -mode=diff` and runs batched `bazel coverage --combined_report=lcov` / `bazel test`) and targeted package tests (`bazel test //<pkg>:all` or `go test -race ./pkg/...`). If coverage is below the bar, run `bazel coverage --combined_report=lcov --instrumentation_filter="^//<pkg>[:/]" //<pkg>:all` (or `./scripts/verify.sh`) and inspect the combined LCOV report (`<bazel info output_path>/_coverage/_coverage_report.dat`) through `scripts/lib/coverage-gate.awk` (93.0% line floor enforced both per package by SF directory and repo-wide, Go sources only; hermetic unit test `scripts/lib/coverage-gate_test.sh`, Bazel target `//:coverage_gate_test`) to fold missing branch cases into canonical test tables in a single pass.
2. Audit `git diff` holistically against the objective (per final escalated tier).
3. Write `PR_DESCRIPTION.md` in the scratch root and submit:
   ```bash
   /share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "feat(scope): concise summary"
   ```
4. End the turn immediately upon submission (`"turn_action": "end_turn"`).
