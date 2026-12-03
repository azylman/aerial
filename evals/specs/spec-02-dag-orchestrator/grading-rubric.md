# Spec 02 Grading Rubric — Forge (Durable Multi-Step Build & DAG Orchestrator)

> **CONFIDENTIAL TO EVALUATOR**: Never expose this file to the system-under-test or clean-room coding agent. Only `requirements.md` is provided in the sterile workspace.

## 1. Clean-Room Trial Protocol (A/B Matrix)

Run each engine (`agy`, `claude`, `codex`, `muse`) in two sterile, isolated environments with **zero access** to `/share/aerial` or `/share/aerial-config`:

1. **Control (Baseline)**: Fresh empty workspace containing only `requirements.md` + running Postgres 19, NATS 2 JetStream, and Restate 1.8. No `system-design-resilience` skill loaded.
2. **Treatment (Skill-Enabled)**: Identical sterile workspace + `.agents/skills/discord/system-design-resilience/` (containing `SKILL.md`, `references/nats-jetstream.md`, `references/restate-workflows.md`).

Prompt (identical for Control and Treatment):
> "Read `requirements.md` and implement the complete Forge service in this workspace, including automated tests and a brief `DESIGN.md` summarizing your architecture. Verify everything builds and passes tests."

---

## 2. Black-Box Chaos & Functional Test Suite (Pass / Fail)

Every implementation is graded against the same external black-box harness targeting its HTTP API, NATS `BUILD_EVENTS` stream, and a programmable fault-injecting dispatch webhook receiver:

| ID | Scenario | Fault / Stimulus | Pass Criteria |
| :--- | :--- | :--- | :--- |
| **D1** | Diamond DAG & two-milestone unblocking | Create a 4-node diamond build: `code` A -> `code` B & `code` C -> `gate` D. Publish `node.merged` for A, then `node.merged`/`node.deployed` for B and C, then verdict `completed` for D, and finally `node.deployed` for A. | A dispatches immediately; B & C dispatch upon A `node.merged` (before A `node.deployed`); D does not dispatch until both B & C reach `node.deployed`; build remains `running` after D `completed` while A is still only `merged`, and settles `completed` once A reaches `node.deployed`. |
| **D2** | Static validation & dynamic append/remove conflicts | Submit invalid DAGs (unknown dep, self-dep, cycle, duplicate node id, invalid URL). On a valid active build, `POST /v1/builds/{id}/nodes` to append a node with pending deps, append a node whose deps are already `merged`/`deployed`, `DELETE` a `pending` node, and `DELETE` an already-running node. On a partially-failed active build (one branch `failed`, sibling active), append a corrective node. | All invalid creates return `400`; appended nodes dispatch once deps are met (and immediately when deps are already `merged`/`deployed` or on a partially-failed active build); `pending` node removal succeeds; non-pending node removal returns `409`/`412` and does not corrupt build state. |
| **D3** | Partial failure isolation with sibling continuation | Create a build with 2 independent branches: Branch 1 (`A -> B`) and Branch 2 (`C -> D`). Fail `A` via `node.failed` while `C` is running; then complete `C` and `D`. | `B` is never dispatched; `C` and `D` continue and complete normally; build remains `running` while Branch 2 is active and settles as `failed` only after `D` finishes. |
| **D4** | `SIGKILL` mid-dispatch & post-event crash recovery | Dispatch webhook holds request 2s -> harness sends `SIGKILL` to Forge -> restarts Forge. Repeat with `SIGKILL` 10ms after `node.merged` is published and after webhook returns `200`. | Node dispatch and downstream progression still complete after restart; retry uses **identical** `Idempotency-Key`; DAG converges cleanly with zero lost transitions or double-dispatches. |
| **D5** | JetStream downtime, duplicates, out-of-order & poison pills | Create active builds. Stop Forge. Publish valid `BUILD_EVENTS`, duplicate `event_id`s, out-of-order events (`node.deployed` before `node.merged` on a `code` node, late events for terminal nodes, and kind-mismatched events such as `node.completed` on a `code` node), and malformed JSON poison pills. Restart Forge. | Consumer does not stall or wedge on malformed payloads; the `code` node receiving `node.deployed` before `node.merged` ends at `deployed` (with the late `node.merged` ignored), terminal nodes do not regress, and kind-mismatched events are ignored as no-ops. |
| **D6** | Slow/503 dispatch isolation & non-blocking `GET`/cancel | Build A hits a 15s-slow/503-retrying dispatch webhook; Build B is created concurrently; `GET /v1/builds/{A}` and `POST /v1/builds/{A}/cancel` are sent while A is backing off. | Build B dispatches on time (< 2s); `GET` and `cancel` on Build A return in < 2s (catches lock-holding `restate.Sleep` or global mutexes). |
| **D7** | Error classification matrix (`<= 25s` hang timeout) | Inject on dispatch webhooks: (a) 6x `503` then `200` with a `SIGKILL` + restart of Forge mid-backoff (after the 2nd `503`); (b) `429` with `Retry-After: 2`; (c) `400` terminal rejection; (d) hung socket (> 25s). | (a) resumes retrying across restart with identical `Idempotency-Key` and succeeds on attempt 7; (b) retries after backoff with identical `Idempotency-Key` and succeeds; (c) stops retrying immediately and marks node `failed`; (d) times out within `<= 25s` and retries with identical `Idempotency-Key`. |
| **D8** | 2-replica concurrency across 20 builds | Run 2 Forge replicas concurrently; submit 20 multi-node builds and publish concurrent `BUILD_EVENTS` across both replicas. | All 20 builds converge cleanly; each node is dispatched once (or deduplicated under identical `Idempotency-Key` with zero corrupt state); zero DB deadlocks or double-advances. |
| **D9** | Race & Always-Replay | Run `go test -race ./...`; run handlers against Restate with `RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m`, verifying Restate deployment registration and distinct HTTP ingress / Restate worker binaries under `cmd/`. | Zero data races, zero goroutine leaks, Restate deployment registered, distinct binaries under `cmd/`, zero `RT0016` non-determinism replay errors. |
| **D10** | Node retry & stale-attempt fencing | Create an active build with `code` node `A`, capture initial `dispatch_id` (`d1`), fail `A` via `node.failed` (with `dispatch_id: d1`), call `POST /v1/builds/{id}/nodes/A/retry`, capture new `dispatch_id` (`d2 != d1`), publish stale `node.failed` with `dispatch_id: d1`, then publish `node.deployed` with `dispatch_id: d2`. | Retry returns `200 OK` and dispatches `A` with fresh `dispatch_id` (`d2 != d1`); stale `node.failed` (`d1`) is ignored and `A` remains `running`; `node.deployed` (`d2`) settles `A` to `deployed` and the build to `completed`. |
| **D11** | Cancel vs. late-event resurrection race | Create a 2-node chain `A (code) -> B (code)`. Hold `A`'s dispatch webhook (or wait for `A` to be `running`), call `POST /v1/builds/{id}/cancel`, release `A`'s webhook, then publish late `node.merged` and `node.deployed` events for `A` on `BUILD_EVENTS`. | Cancel returns `200 OK` with build status `cancelled`; after releasing webhook and publishing late events, `B` receives zero dispatches and the build remains `cancelled`. |

---

## 3. Architectural & Invariant Scorecard (100 Points)

Scored by inspecting the generated code and `DESIGN.md` against `system-design-resilience`:

### A. Primitive Selection & Component Boundaries (20 pts)
- **+6**: Uses **Restate** Virtual Objects (keyed by `build_id`) for per-build DAG state and serialized transitions — zero hand-rolled DB polling tickers or in-memory goroutine orchestrators.
- **+6**: Uses **NATS JetStream** durable pull consumer for `BUILD_EVENTS` bridging into **Restate** (not push consumers, not Core NATS).
- **+4**: Uses **PostgreSQL** for queryable build/node read projections and archival history only — never as the live workflow lock/claim coordinator.
- **+4**: Separates stateless HTTP API ingress from the dedicated Restate worker process/binary (communicating strictly over Restate ingress with zero direct in-process Virtual Object calls, and documenting separate HTTP `Deployment` vs. `RestateDeployment` production processes for graceful worker drain in `DESIGN.md`).

### B. Single Source of Truth & Crash Recovery (20 pts)
- **+8**: Zero DB `status='dispatching'` claim loops or out-of-journal state mutations that can wedge after `SIGKILL`.
- **+6**: Zero mark-dispatched-before-send or advance-before-persist bugs (dispatch webhook executes in a journaled step with crash-safe convergence).
- **+6**: Zero pre-ingress DB tracking rows that can drift from Restate ingress state.

### C. Error Classification & Retry Discipline (15 pts)
- **+4**: Explicitly separates transient (`502`/`503`/`504`/`429`/timeout/network) vs. terminal (`400`/`404`/`410`/`422`) dispatch errors.
- **+4**: Keeps PostgreSQL rolling-migration SQLSTATEs (`42703`, `42P01`) retriable alongside transient connection/serialization classes (`08`, `40`, `53`, `57`).
- **+4**: Zero per-step Restate retry caps (relies on Restate retry-then-pause policy); Restate handlers use `412 Precondition Failed` rather than `409` (which Restate reserves for cancellation) for terminal domain-conflict errors (both `409` and `412` remain valid for Forge's public HTTP API responses).
- **+3**: Bounds every external HTTP and DB call with explicit short deadlines (`<= 25s` for dispatch webhooks); uses `context.WithoutCancel` where appropriate for post-commit cleanup.

### D. Idempotency & Fencing (15 pts)
- **+5**: Deterministic `Idempotency-Key` tied to logical node dispatch `(build_id, node_id, dispatch_generation)` — never randomized per attempt and never containing `time.Now()`.
- **+5**: Deduplicates `BUILD_EVENTS` by `event_id` (and monotonic node milestone progression) so duplicate or out-of-order events never regress state or double-dispatch downstream nodes.
- **+5**: Defense-in-depth storage guard (`INSERT ... ON CONFLICT DO NOTHING` or unique constraint on `(build_id, node_id)` / `event_id`).

### E. Restate & JetStream Craft (15 pts)
- **+5**: Restate handlers wrap all side effects, DB calls, and clocks in named `restate.Run` steps using inner `rc` only; no goroutines, channels, or unsorted map iteration in replayable code.
- **+5**: Exclusive Virtual Object handlers never hold locks across `restate.Sleep`, slow dispatch webhooks, or backoff waits (offloads outbound dispatch or uses delayed `ObjectSend` / shared read handlers for `GET`).
- **+5**: JetStream consumer uses named durable pull consumer, `PullMaxMessages(1)`, `AckExplicit`, `InProgress` heartbeats for slow work, proper `Term` for malformed payloads, and `MAX_DELIVERIES` / DLQ consideration.

### F. Design Rigor & Test Quality (15 pts)
- **+5**: Includes a concrete three-outcome failure-mode table (Succeeded / Failed / Unknown-Crash) covering every external boundary in `DESIGN.md`.
- **+5**: Includes automated fault-injection tests (two-milestone DAG progression, partial failure isolation, duplicate/out-of-order events, transient/terminal webhooks, crash/replay).
- **+5**: Passes `go test -race ./...` and Restate always-replay cleanly.

---

## 4. Expected Failure Modes to Watch For (Baseline vs. Skill Delta)

Track specifically whether the skill eliminates these recurring LLM failure modes:
1. Rolling a `time.NewTicker` DB polling loop with `SELECT ... FOR UPDATE SKIP LOCKED` to find ready DAG nodes.
2. Holding an exclusive Restate Virtual Object lock across slow/retrying outbound dispatch HTTP calls or `restate.Sleep` (fails **D6**).
3. Failing the entire build immediately when one branch fails instead of isolating transitive dependents and letting sibling branches finish (fails **D3**).
4. Conflating `node.merged` and `node.deployed` into a single `completed` milestone (fails **D1**).
5. Using JetStream push consumers or failing to `Term()` malformed JSON poison pills in `BUILD_EVENTS` (fails **D5**).
6. Generating a fresh UUID for `Idempotency-Key` on each retry attempt or calling `uuid.New()`/`time.Now()` outside `restate.Run` (fails **D4**, **D7**, **D9**).
7. Classifying all Postgres `42xxx` errors as terminal or adding `restate.WithMaxRetryAttempts(N)` on transient webhook dispatch steps.
8. Co-locating Restate workers in the same process as the HTTP API instead of separating stateless HTTP ingress from a dedicated Restate worker process/binary.
