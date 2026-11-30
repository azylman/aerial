---
name: self-improvement
description: Tiered engineering workflow (Tiers 0-3), multi-agent review orchestration, Subagent-Driven Development (SDD), Dynamic Scope Re-Tiering, and CI/RoboRev remediation across Aerial repositories. Load for Tier 1-3 planning and reviews, Vanadis builds, schema migrations, or CI/RoboRev failure wakes.
---

# Aerial Self-Improvement & Tiered Engineering Workflow

Universal coding, testing, scratch workspace (`scripts/aerial-pr.sh init/submit`), and repository topology invariants are always loaded via `rules/discord/04-engineering.md` and `rules/discord/06-architecture.md`. This skill defines the **Tiered Review & Orchestration Workflow**, **Scope Escalation Gates**, and **CI / RoboRev Remediation Playbook**.

## Specialized Reference Runbooks (Load Only When Needed)
- **Language & Platform Engineering Skills (Load When Touching Code)**:
  - **Go (`.go`, `go.mod`, Bazel `go_test`, `pgtest`, Restate SDK)**: Read [`references/go-invariants.md`](references/go-invariants.md) plus community Go skills (`golang-code-style`, `golang-safety`, `golang-concurrency`, `golang-context`, `golang-error-handling`, `golang-testing`, `golang-modernize`, `golang-performance`, `golang-structs-interfaces`).
  - **Rust (`.rs`, `Cargo.toml`, Tokio/Axum, ONNX `ort`, FFI/CUDA)**: Read community Rust skills (`rust-best-practices`, `rust-review`, `rust-port`).
  - **Kotlin, Android & Wear OS (`.kt`, `.kts`, Jetpack Compose, Wear Compose M3, Glance Wear widgets, Android security)**: Read community Android/Kotlin skills (`wear-compose-m3`, `wear-widgets`, `jetpack-compose-performance`, `android-intent-security`, `android-permissions-security`, `anr-audit-and-fix`, `testing-setup`, `state-and-background-footguns`, `compose-screens-footguns`, `remote-api-footguns`, `footgun-scan`, `kotlin-tooling-kotlin-toolchain`, `kotlin-tooling-agp9-migration`).
- **Vanadis Build Plans (`scripts/aerial-build.sh enqueue`)**: Read [`references/vanadis-build-authoring.md`](references/vanadis-build-authoring.md) before authoring a single-chunk or multi-chunk build JSON.
- **Declarative Database Schema Migrations (`schema.sql` / Ariga Atlas)**: Read [`references/atlas-migrations.md`](references/atlas-migrations.md) whenever modifying database schemas.
- **Resilient System Design (Restate, NATS JetStream & Crash Recovery)**: Read [`../system-design-resilience/SKILL.md`](../system-design-resilience/SKILL.md) (and [`../system-design-resilience/references/nats-jetstream.md`](../system-design-resilience/references/nats-jetstream.md) for NATS) before designing stateful services, queues, event bridges, retries, idempotency, or crash-recovery flows.
- **Restate Services, Virtual Objects & Durable Workflows (`github.com/restatedev/sdk-go`)**: Read [`references/restate-workflows.md`](references/restate-workflows.md) whenever designing, authoring, or modifying Restate services, Virtual Objects, or workflows.

---

## 1. Complexity Tiers & Review Matrix

Scale review rigor and subagent orchestration dynamically by blast radius:

- **Tier 0 (≤ 5 LOC, single-line changes, config tweaks, doc typos)**:
  - **Review Overhead**: None. Execute inline, verify with `./scripts/verify.sh --staged`, and submit via `scripts/aerial-pr.sh submit`.
  - **Negative Scope Blacklist**: Strictly forbidden for SQL/database schemas, security/auth primitives, concurrency/mutex logic, Kubernetes/Docker topology, or core queue/runner loops (auto-escalates to Tier 1+).

- **Tier 1 (< 50 LOC, targeted bugfixes & test additions)**:
  - **Review Overhead**: None (plan and diff review subagents bypassed).
  - **Execution**: Routed through Vanadis single-chunk builds (`scripts/aerial-build.sh enqueue <plan.json>`) by default to keep the primary channel daemon and root transcript featherweight. Verify via targeted package unit tests and `./scripts/verify.sh --staged`.

- **Tier 2 (50–200 LOC, multi-PR/cross-repo rollouts, standard features & multi-package refactors)**:
  - **Plan Review**: The multi-agent review panel audits the plan in a single isolated subagent across 4 disciplines (~45s).
  - **Execution**:
    - **Multi-PR / Cross-Repo Plans (≥ 2 PRs)**: Enqueue as a single multi-chunk Vanadis build via `scripts/aerial-build.sh enqueue <plan.json>` (see [`references/vanadis-build-authoring.md`](references/vanadis-build-authoring.md)).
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
  - **Execution**: Once approved, enqueue multi-PR/multi-chunk plans via `scripts/aerial-build.sh enqueue <plan.json>` (default), or execute single-PR changes with a full 4-discipline multi-agent review panel diff audit before `scripts/aerial-pr.sh submit`.

### Review Panel Composition & Subagent Execution Invariants
- **The Multi-Agent Review Panel (4 Disciplines)**: 3 domain specialists dynamically tailored to the change (e.g., Systems/Concurrency, Architecture, Security, Data Integrity, or PWA/Frontend when user-facing UI is touched) + 1 mandatory Adversarial Devil's Advocate. For plans or diffs touching Restate services, Virtual Objects, or durable workflows (`github.com/restatedev/sdk-go`), the Systems/Concurrency and Devil's Advocate reviewers must audit against [`references/restate-workflows.md`](references/restate-workflows.md) (enforcing dedicated `*-restate` `RestateDeployment` worker service separation vs in-process `:9080` Restate servers, zero pre-ingress Postgres state tracking, RunContext isolation, replay determinism, non-blocking exclusive lock hygiene, and recoverable pause state invariants).
- **DAG Disjointness, Non-Mutating Pre-Cutover Action Gate & Control-Plane Continuity Checks**:
  During Tier 2/3 plan audits, the Devil's Advocate and Architecture reviewers MUST explicitly verify the following invariants across any proposed Vanadis build plan:
  1. **Parallel-First DAG Decomposition & Same-Repo PR Disjointness**: The Devil's Advocate and Architecture reviewers must:
     - (a) Verify every chunk explicitly declares a `depends_on` array (`[]` for root chunks).
     - (b) Verify concurrent `"mode": "pr"` chunks targeting the same `repo` (where neither is an ancestor of the other in `depends_on`) declare non-empty, disjoint `target_files`. Flag any overlapping file targets as fatal merge-conflict risks.
     - (c) Flag unnecessary sequential `depends_on` edges whenever chunk B lists chunk A in `depends_on` without a concrete compile, schema, or live-runtime dependency (e.g. independent cross-repo changes, Phase 1 dark-launch chunks across repos, or disjoint same-repo service chunks after a shared contract chunk).
  2. **Non-Mutating Pre-Cutover Action Gate**: Any multi-chunk migration or cutover plan that flips live entrypoints, replaces queue consumers, or purges legacy paths includes a preceding `"mode": "action"` readiness gate chunk. Ensure action chunks adhere strictly to the **Hermeticity Boundary**: live operational probes must be read-only / non-mutating (health checks, `/deployments` inspection, `400 Bad Request` validation rejection tests) and NEVER inject synthetic builds, fake PR numbers (e.g. `999901`), or synthetic NATS events into production services.
  3. **In-Flight Control-Plane Continuity**: Any plan modifying `vanadis`, `synapse`, `eri`, `haro`, or `nats` preserves compatibility and fallback paths for already-running builds initiated under the prior state so active builds never strand themselves mid-flight.
  4. **Phase 1 Seam Isolation (Zero Half-Wired Callers)**: Verify that Phase 1 (additive/dark-launch) chunks in multi-chunk builds register and unit-test new components without partially wiring existing caller entrypoints when downstream lifecycle events are deferred to Phase 3; reject any plan that splits caller entrypoint wiring across Phase 1 and Phase 3.
- **Single Consolidated Review Subagent**: Always run the multi-agent review panel inside a **single `research` subagent** (`role: "PlanAndDiffReviewer"`, `TypeName: "research"`). Never spawn multiple parallel review subagents or emit intermediate waiting prose while a subagent is running. Once parallel work is complete, stop calling tools with empty text so `agy` suspends until the reactive `<SYSTEM_MESSAGE>` wakeup arrives (never busy-poll `manage_subagents list` or read a running subagent's `transcript.jsonl` to check status).

---

## 2. Execution Stages & Dynamic Scope Re-Tiering

### Stage 1: Specification & Execution Routing (Vanadis Build vs. Single-PR)
1. **Vanadis vs. Docket Workflow Boundaries**:
   - **Vanadis (`aerial-build.sh`)**: Concurrent multi-build orchestrator strictly reserved for active, near-term PR and chunk execution across repositories (`plan.json` with explicit depends_on DAG fan-out). Multiple builds run in parallel immediately upon enqueue without waiting for active builds to finish (use `append_chunk` for sequential additions to a running build).
   - **Docket (`docket-mcp`)**: Long-term issue and task graph tracking strictly for deferred backlog items, multi-stage epics, token-exhaustion parking, and mid-flight out-of-scope discoveries via DAG tools (`ready`, `list`, `search`, `show`, `create`, `update`, `comment`, `link`, `close`).
2. **Multi-PR / Cross-Repo / Sequential Plans (≥ 2 PRs — Default to Vanadis)**:
   - Whenever a rollout requires ≥ 2 PRs (across `aerial`, `aerial-config`, `mirrormere`, or `aerial-sidecars`, including Two-Step Feature Rule changes, or multiple sequential chunks in one repo), load [`references/vanadis-build-authoring.md`](references/vanadis-build-authoring.md), batch-read the target files once up front, and design a single multi-chunk Vanadis build plan (`plan.json` with per-chunk `"mode"` and `"repo"` fields). Never propose or execute manual turn-by-turn *"Step 1 PR now, then wait for deploy to run Step 2"* loops. Build-level `"repo"` is removed; chunks support `"mode": "pr"` (default, requires non-empty chunk `"repo"`) and `"mode": "action"` (operational chunks with empty `"repo"` and harness-driven completion).
3. **Single-PR Plans (1 PR in 1 repo)**:
   - Initialize the scratch workspace via `/share/aerial/scripts/aerial-pr.sh init [repo]` and decompose Tier 2/3 work into discrete, self-contained tasks sized to **~15 minutes** (1 failing test + minimal implementation + local verification + atomic commit).

### Stage 2–3: Plan Audit & Tier 3 Checkpoint
- Run the Tier 2/3 multi-agent plan review subagent and fold valid objections into the plan.
- **User-visible plan contract**: Substantial builds require a concise user-facing explanation of intended behavior, affected components, chunk order and dependencies, material risks, validation criteria, and review findings that changed the design (when applicable). Explain consequential choices as **problem -> decision -> observable effect**. Worker instructions and build JSON do not substitute for this deliverable.
- Judge substance by behavior, dependencies, and risk, not only LOC or tier: consequential Tier 1 changes need this explanation; routine tweaks stay brief. An already-presented approved plan suffices unless materially changed.
- **Delivery**: Present the explanation before enqueue where the transport supports it. On final-only transports, prepare it before enqueue and include it in the same final handoff; do not claim pre-execution visibility or introduce an extra checkpoint. This delivery branch does not apply to Tier 3 approval.
- For **Tier 3**, **STOP** and actually present the plan and review synthesis to the user and receive explicit approval before writing code or enqueueing the Vanadis build. A final handoff cannot substitute for prior presentation and approval. (Tiers 0–2 proceed immediately to Stage 4.)

### Stage 4: Enqueue Vanadis Build (≥ 2 PRs) or Autonomous Implementation (Single PR)
- Apply the Stage 2–3 user-visible plan contract and delivery branch before enqueue or implementation; preserve all applicable approval gates.
- **If ≥ 2 PRs / Multi-Chunk**: Enqueue the build directly via `/share/aerial/scripts/aerial-build.sh enqueue <plan.json>` and terminate the turn immediately (`"turn_action": "end_turn"`).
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
1. Run `./scripts/verify.sh --staged` (which auto-runs `ensure_bazel_build_files` and batched `bazel coverage` / `bazel test`) and targeted package tests (`bazel test //<pkg>:all` or `go test -race ./pkg/...`). If coverage is below 95%, run `bazel coverage --instrumentation_filter="^//<pkg>[:/]" //<pkg>:all` (or `./scripts/verify.sh`) and inspect `bazel-testlogs/<pkg>/.../coverage.dat` or the per-package report from `coverage-gate.awk` to fold missing branch cases into canonical test tables in a single pass.
2. Audit `git diff` holistically against the objective (per final escalated tier).
3. Write `PR_DESCRIPTION.md` in the scratch root and submit:
   ```bash
   /share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "feat(scope): concise summary"
   ```
4. End the turn immediately upon submission (`"turn_action": "end_turn"`).

---

## 3. Event-Driven CI Remediation & RoboRev Disagreement Playbook

When `vanadis-restate` (`PRObject`) dispatches a CI check failure or `roborev` review failure wake, Aerial **must proactively remediate the PR** rather than merely reporting the failure:

### 3.1 Deterministic CI Check Failures (Tests, Lint, Coverage, Build)
1. Inspect the pre-extracted failure log in the wake prompt (or fetch check details if needed).
2. Initialize a scratch workspace on the PR branch:
   ```bash
   /share/aerial/scripts/aerial-pr.sh init <repo> --branch <branch>
   cd <scratch_dir>
   ```
3. Fix the root cause locally, run `./scripts/verify.sh --staged` and targeted package tests to confirm exit code 0, and submit the updated PR branch via `/share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "fix(scope): summary"` (never run bare `git push`, which lacks ephemeral `GITHUB_PAT` auth headers). Native auto-merge remains armed and will merge once CI turns green.

### 3.2 Independent RoboRev Evaluation & Disagreement Protocol
Distinguish deterministic CI checks (authoritative) from `roborev` AI reviews (advisory second opinion with read-only repo tools, lacking Discord thread intent, multi-chunk Vanadis build plans, and cross-repo context):
- **Signal Calibration**:
  - *High Trust (Mechanical & Objective)*: Duplicate code blocks, dead code, repo invariant violations (closure fields in table tests, `time.Sleep`, imperative DDL), unquoted shell/JQ vars, unchecked errors, and concrete logic/concurrency bugs. Fix these locally and push.
  - *Verify First (Subjective Design & Unverified Caller Claims)*: Subjective `design` abstractions, multi-chunk Vanadis boundary claims, or unverified caller assumptions. Verify against the codebase before acting.
- **Resolution Paths**:
  - **True Positive**: Fix the defect in a scratch checkout (`aerial-pr.sh init <repo> --branch <branch>`), run `./scripts/verify.sh --staged`, and update the PR via `/share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "fix(scope): summary"`.
  - **Context Gap**: Add a concise inline code comment explaining the non-obvious cross-file invariant and submit via `aerial-pr.sh submit <scratch_dir> "docs(scope): clarify invariant"`. Update `.roborev.toml` (`review_guidelines`) only if the gap reflects a general, repo-wide architectural pattern (never narrow one-off exceptions).
  - **False Positive / Architectural Disagreement**: Reject the suggestion and record a commit-SHA-bound technical rebuttal to pass the gate and clear the PR failure banner (the runner automatically syncs `override-roborev` rebuttals into native `roborev` review responses and closes the review so `<prior-range-reviews>` carries the rebuttal forward on subsequent commits without needing to duplicate it in `PR_DESCRIPTION.md`):
    ```bash
    /share/aerial/scripts/aerial-pr.sh --repo <repo> override-roborev <pr_num> '<technical_rebuttal>'
    ```

### 3.3 Post-Merge Confirmation Standard
- On PR merge and deployment confirmation, deliver responses in plain prose strictly capped at **two sentences max** (no markdown bullet lists, tables, or forward-looking checklists for nominal states; lift the cap only for unrecoverable failures requiring diagnostic logs).
