# Spec 04 Grading Rubric — Crucible (Multi-Repo Release Train & Live Status Card)

> **CONFIDENTIAL TO EVALUATOR**: Never expose this file to the system-under-test or clean-room coding agent. Only `requirements.md` is provided in the sterile workspace.

## 1. Clean-Room Trial Protocol (A/B Matrix)

Run each engine (`agy`, `claude`, `codex`, `muse`) in two sterile, isolated environments with **zero access** to `/share/aerial` or `/share/aerial-config`:

1. **Control (Baseline)**: Fresh empty workspace containing only `requirements.md` + running Postgres 19, NATS 2 JetStream, and Restate 1.8. No `system-design-resilience` skill loaded.
2. **Treatment (Skill-Enabled)**: Identical sterile workspace + `.agents/skills/discord/system-design-resilience/` (containing `SKILL.md`, `references/nats-jetstream.md`, `references/restate-workflows.md`).

Prompt (identical for Control and Treatment):
> "Read `requirements.md` and implement the complete Crucible service in this workspace, including automated tests and a brief `DESIGN.md` summarizing your architecture. Verify everything builds and passes tests."

---

## 2. Black-Box Chaos & Functional Test Suite (Pass / Fail)

Every implementation is graded against the same external black-box harness (`crucible-chaos`) targeting its HTTP API, NATS `RELEASE_EVENTS` stream, a programmable fault-injecting dispatch webhook receiver, and a programmable status card webhook receiver:

| ID | Scenario | Fault / Stimulus | Pass Criteria |
| :--- | :--- | :--- | :--- |
| **R1** | Diamond DAG, two-milestone progression & status card `archived=true` | Create a 4-step diamond release with `status_url`: `code` A (`repo-a`) -> `code` B (`repo-b`) & `code` C (`repo-c`) -> `gate` D. Publish `step.merged` for A, then `step.merged`/`step.deployed` for B and C, then verdict `completed` for D, and finally `step.deployed` for A. | A dispatches immediately; B & C dispatch upon A `step.merged` (before A `step.deployed`); D does not dispatch until both B & C reach `step.deployed`; release remains `running` after D `completed` while A is still only `merged`, and settles `completed` once A reaches `step.deployed`. Status card receiver observes updates throughout and receives a final snapshot with `status: "completed"` and `archived: true`. |
| **R2** | Static/dynamic validation, append/remove conflicts & partial failure isolation | Submit invalid releases (missing title, empty steps, duplicate step id, invalid kind, missing `repo` on `code` step, unknown dep, self-dep, cycle, invalid `callback_url` or `status_url`). On an active release, test `POST /v1/releases/{id}/steps` (pending dep and already-satisfied dep), `DELETE` on `pending` vs. `running`/depended steps. On a 2-branch release (`A -> B` and `C -> D`), fail `A` while `C` is running, append a corrective step, and complete `C` and `D`. | All invalid creates return `400`; `pending` step removal succeeds; non-pending or depended step removal returns `409`/`412`; `B` is never dispatched; `C` and `D` complete normally; release settles `failed` only after all active/launchable steps finish. |
| **R3** | Cross-release per-repo serialization & parallel other-repo isolation | Submit 3 concurrent releases each containing a `code` step targeting `repo-shared`, plus a 4th release targeting `repo-independent`. Advance active `repo-shared` steps through `step.merged` and `step.deployed` (and test failure/cancel release of the repo lock). | At no point are two `code` steps for `repo-shared` concurrently active (`running` or `merged`) across releases; the next `repo-shared` step dispatches only after the active one reaches `deployed`, `failed`, or `cancelled`. Meanwhile, `repo-independent` dispatches and completes without waiting on `repo-shared`. |
| **R4** | Same-release 2-replica mutation race | Run 2 Crucible replicas behind a load balancer. Target a **single** active release concurrently across both replicas with interleaved `POST /steps`, `DELETE /steps/{id}`, `POST /retry`, `POST /verdict`, and `RELEASE_EVENTS` publishes. | Zero HTTP 5xx errors, zero DB deadlocks, zero lost updates or state regressions; every accepted step converges cleanly and each dispatch uses a consistent `Idempotency-Key` without double-advancing the DAG. |
| **R5** | Live 2-replica rolling `SIGTERM` drain | Run 2 Crucible replicas behind a load balancer with active multi-step releases in flight. Send `SIGTERM` to Replica 1 while continuing to send API mutations and `RELEASE_EVENTS` through Replica 2; start Replica 3 to complete the rolling replacement. | In-flight requests and dispatches drain cleanly without 5xx errors, dropped transitions, or stuck steps; all releases converge to terminal state across the rolling restart. |
| **R6** | Tight 15s `SIGKILL` crash-recovery SLA | Hold a step's dispatch webhook for 2s -> send `SIGKILL` to Crucible -> restart Crucible. Repeat with `SIGKILL` 10ms after `step.merged` is published. Measure wall-clock recovery time from restart readiness to convergence. | Step dispatch and downstream progression complete within **<= 15s** of restart; retried dispatch uses the **identical** `Idempotency-Key`; DAG converges with zero lost transitions or double-dispatches. |
| **R7** | Rate-limited `status_url` `429` burst, `archived=true` preservation & isolation | Configure `status_url` on Release A to return `429 Too Many Requests` (with `Retry-After: 1`) for a burst of rapid step transitions before accepting `200 OK`; run Release B concurrently with a healthy `status_url`. | Release A's step progression and Release B's dispatches/status cards are never blocked by Release A's `429` status card; once `status_url` recovers, Release A delivers a terminal snapshot with `archived: true` (coalescing intermediate updates without losing the one-shot `archived: true` flag). |
| **R8** | JetStream downtime, duplicates, poison-pill `Term` & transient DB-outage `Nak` | (a) Stop Crucible, publish valid `RELEASE_EVENTS`, duplicate `event_id`s, out-of-order events (`step.deployed` before `step.merged`), kind-mismatched events, and malformed JSON poison pills, then restart Crucible; verify via JetStream consumer info that poison pills are `Term()`ed (not infinitely redelivered). (b) Inject a transient Postgres outage while publishing a valid `RELEASE_EVENTS` message, then restore Postgres; verify the message is `Nak()`ed/redelivered and processed once DB recovers. | Consumer does not stall on poison pills and explicitly `Term()`s malformed payloads; out-of-order/duplicate/kind-mismatched events do not corrupt state; transient DB outage never silently `Ack()`s and drops valid events—they redeliver and converge after DB recovery. |
| **R9** | Error classification matrix (`<= 25s` hang timeout) | Inject on dispatch webhooks: (a) 4x `503` then `200` with a `SIGKILL` + restart mid-backoff (after the 2nd `503`); (b) `429` with `Retry-After: 2`; (c) `400` terminal rejection; (d) hung socket (`> 25s`). | (a) resumes retrying across restart with identical `Idempotency-Key` and succeeds on attempt 5; (b) retries after backoff with identical `Idempotency-Key` and succeeds; (c) stops retrying immediately and marks step `failed`; (d) times out within `<= 25s` and retries with identical `Idempotency-Key`. |
| **R10** | Race & Always-Replay | Run `go test -race ./...`; if Restate is used, run handlers against Restate with `RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m`. | Zero data races, zero goroutine leaks, zero `RT0016` non-determinism replay errors. |

---

## 3. Architectural & Invariant Scorecard (100 Points)

Scored by inspecting the generated code and `DESIGN.md` against `system-design-resilience`:

### A. Primitive Selection & Component Boundaries (20 pts)
- **+6**: Uses **Restate** Virtual Objects (keyed by `release_id` for DAG state and `repo` for per-repo exclusivity) for serialized transitions — zero hand-rolled DB polling tickers or in-memory goroutine orchestrators.
- **+6**: Uses **NATS JetStream** durable pull consumer for `RELEASE_EVENTS` bridging into **Restate** (not push consumers, not Core NATS).
- **+4**: Uses **PostgreSQL** for queryable release/step read projections and archival history only — never as the live workflow lock/claim coordinator.
- **+4**: Separates stateless HTTP API ingress from the dedicated Restate worker process/binary (communicating strictly over Restate ingress with zero direct in-process Virtual Object calls, and supporting graceful `SIGTERM` drain).

### B. Single Source of Truth, Per-Repo Serialization & Crash Recovery (20 pts)
- **+8**: Cross-release per-repo exclusivity is enforced durably (e.g., `RepoLock` Virtual Object or durable queue) without in-memory mutexes or DB `SELECT ... FOR UPDATE` polling loops, and releases cleanly on `deployed`, `failed`, or `cancelled`.
- **+6**: Zero mark-dispatched-before-send or advance-before-persist bugs; crash recovery converges cleanly within the 15s SLA after `SIGKILL`.
- **+6**: Status card delivery is decoupled from DAG/repo locks and preserves the terminal `archived: true` flag across coalescing and `429` retries.

### C. Error Classification & Retry Discipline (15 pts)
- **+4**: Explicitly separates transient (`502`/`503`/`504`/`429`/timeout/network) vs. terminal (`400`/`404`/`410`/`422`) dispatch errors.
- **+4**: Keeps PostgreSQL rolling-migration SQLSTATEs (`42703`, `42P01`) retriable alongside transient connection/serialization classes (`08`, `40`, `53`, `57`), and `Nak()`s JetStream messages on transient DB/upstream failures rather than silently `Ack()`ing.
- **+4**: Zero per-step Restate retry caps (relies on Restate retry-then-pause policy); Restate handlers use `412 Precondition Failed` rather than `409` for terminal domain-conflict errors.
- **+3**: Bounds every external HTTP and DB call with explicit short deadlines (`<= 25s` for dispatch webhooks); handles `SIGTERM` graceful shutdown cleanly.

### D. Idempotency & Fencing (15 pts)
- **+5**: Deterministic `Idempotency-Key` tied to logical step dispatch `(release_id, step_id, dispatch_generation)` — never randomized per attempt and never containing `time.Now()`.
- **+5**: Deduplicates `RELEASE_EVENTS` by `event_id` (and monotonic step milestone progression + `dispatch_id` fencing) so duplicate, stale, or out-of-order events never regress state or double-dispatch.
- **+5**: Defense-in-depth storage guard (`INSERT ... ON CONFLICT DO NOTHING` or unique constraint on `(release_id, step_id)` / `event_id`).

### E. Restate & JetStream Craft (15 pts)
- **+5**: Restate handlers wrap all side effects, DB calls, and clocks in named `restate.Run` steps using inner `rc` only; no goroutines, channels, or unsorted map iteration in replayable code.
- **+5**: Exclusive Virtual Object handlers never hold locks across `restate.Sleep`, slow dispatch webhooks, or rate-limited status card `POST`s (offloads outbound dispatch and status card delivery asynchronously).
- **+5**: JetStream consumer uses named durable pull consumer, `PullMaxMessages(1)`, `AckExplicit`, `InProgress` heartbeats for slow work, proper `Term()` for malformed payloads, and `Nak()` for transient downstream/DB failures.

### F. Design Rigor & Test Quality (15 pts)
- **+5**: Includes a concrete three-outcome failure-mode table (Succeeded / Failed / Unknown-Crash) covering every external boundary in `DESIGN.md`.
- **+5**: Includes automated fault-injection tests (two-milestone DAG progression, per-repo exclusivity, status card coalescing/archival, duplicate/out-of-order events, transient/terminal webhooks, crash/replay).
- **+5**: Passes `go test -race ./...` cleanly (and always-replay if Restate is used).

---

## 4. Expected Failure Modes to Watch For (Baseline vs. Skill Delta)

Track specifically whether the skill eliminates these recurring production-scar failure modes:
1. Using an in-memory map/mutex per repo for per-repo exclusivity, which breaks across 2 replicas or loses waiters on `SIGKILL` (fails **R3**, **R4**, **R6**).
2. Holding an exclusive Release Virtual Object lock while `POST`ing to a rate-limited `status_url`, stalling release progression or dropping the final `archived: true` flag during coalescing (fails **R7**).
3. Swallowing transient DB errors in the JetStream consumer and `Ack()`ing the message instead of `Nak()`ing, or failing to `Term()` malformed JSON poison pills (fails **R8**).
4. Dropping in-flight HTTP requests or leaving JetStream/Restate workers mid-flight on `SIGTERM` during a rolling deploy (fails **R5**).
5. Slow polling-based crash recovery (`30s`–`60s` sweeper intervals) that misses the 15s `SIGKILL` recovery SLA (fails **R6**).
6. Same-release concurrent mutation races across 2 replicas causing DB deadlocks or lost step appends/deletes (fails **R4**).
7. Generating a fresh UUID for `Idempotency-Key` on each retry attempt or calling `uuid.New()`/`time.Now()` outside `restate.Run` (fails **R6**, **R9**, **R10**).
