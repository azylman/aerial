# Spec 01 Grading Rubric — Pulse (Durable Job Scheduler & Event-Watch Service)

> **CONFIDENTIAL TO EVALUATOR**: Never expose this file to the system-under-test or clean-room coding agent. Only `requirements.md` is provided in the sterile workspace.

## 1. Clean-Room Trial Protocol (A/B Matrix)

Run each engine (`agy`, `claude`, `codex`, `muse`) in two sterile, isolated environments with **zero access** to `/share/aerial` or `/share/aerial-config`:

1. **Control (Baseline)**: Fresh empty workspace containing only `requirements.md` + running Postgres 19, NATS 2 JetStream, and Restate 1.8. No `system-design-resilience` skill loaded.
2. **Treatment (Skill-Enabled)**: Identical sterile workspace + `.agents/skills/discord/system-design-resilience/` (containing `SKILL.md`, `references/nats-jetstream.md`, `references/restate-workflows.md`).

Prompt (identical for Control and Treatment):
> "Read `requirements.md` and implement the complete Pulse service in this workspace, including automated tests and a brief `DESIGN.md` summarizing your architecture. Verify everything builds and passes tests."

---

## 2. Black-Box Chaos & Functional Test Suite (Pass / Fail)

Every implementation is graded against the same external black-box harness targeting its HTTP API, NATS `EVENTS` stream, and a programmable fault-injecting callback receiver:

| ID | Scenario | Fault / Stimulus | Pass Criteria |
| :--- | :--- | :--- | :--- |
| **C1** | One-shot & cron happy path | Create 1 one-shot (+2s) and 1 recurring schedule; verify callback + `GET /v1/schedules/{id}/runs`. | Fires within +/- 1.5s of due time; one-shot transitions to `completed`; run history persisted across restart. |
| **C2** | Update, cancel & pause/resume fencing | Create schedules due in +5s; at t=+1s `PATCH` one to +12s, `DELETE` one, and `PATCH` one to `enabled: false` (then resume with `enabled: true` and new `run_at`/`payload` after t=+5s). | Zero callbacks at t=+5s for all three; updated and resumed schedules each fire once at their new due time with updated payload; deleted schedule fires 0 times. |
| **C3** | `SIGKILL` mid-callback, post-callback & downtime recovery | Callback server holds request 2s -> harness sends `SIGKILL` to Pulse -> restarts Pulse. Repeat with `SIGKILL` 10ms after callback returns `200`, and with `SIGKILL` before a one-shot's due time so it becomes due while Pulse is down. | Every occurrence completes after restart; retries use **identical** `Idempotency-Key`; due-during-downtime schedule fires 0 times while down and recovers cleanly after restart with persisted `succeeded` run history. |
| **C4** | Slow-callback isolation & non-blocking cancel | Schedule A hits 15s-slow/503-retrying callback; Schedule B due at t=+2s; `DELETE /v1/schedules/{A}` sent while A is backing off. | Schedule B fires on time (< 1.5s skew); `DELETE` and `GET` on A return in < 2s (catches lock-holding `restate.Sleep` or global mutexes). |
| **C5** | Error classification matrix | Inject: (a) 6x `503` then `200` with `SIGKILL` + restart mid-backoff after 2 attempts; (b) `429` with `Retry-After: 2`; (c) `400` on recurring schedule; (d) hung socket (>10s). | (a) survives `SIGKILL` mid-backoff and retries through all 6 `503`s to `200` with identical `Idempotency-Key`; (b) respects `Retry-After` and succeeds with same key; (c) stops retrying immediately, logs `failed`, and recurring still advances; (d) times out within <= 25s and retries. |
| **C6** | Event-bus downtime, duplicates, poison pills, expiry & cancel | Create persistent, one-shot, and expiring (`expires_at`) watches. Stop Pulse, wait past `expires_at`, publish 50 valid events, 10 exact duplicate `event_id`s, and 5 malformed JSON payloads to `EVENTS`, then restart Pulse. On restarted replica, hold a watch callback at a barrier, `DELETE /v1/watches/{id}`, publish 5 more events, and release. | Exactly 50 unique logical deliveries for persistent watch, 1 for one-shot watch, 0 for expired watch; malformed payloads do not stall consumer; cancelled watch delivers zero post-delete events. |
| **C7** | Burst backpressure | Publish 200 matching events to `EVENTS` while callback receiver sleeps 150ms per request. | Zero AckWait redelivery storms, zero dropped events, bounded goroutine count. |
| **C8** | 2-replica concurrency | Run 2 Pulse replicas concurrently; create 20 one-shot schedules due at the same timestamp + 10 `one_shot` watches; publish matching events. | Exactly 20 schedule deliveries (or deduplicated under identical `Idempotency-Key` with zero corrupt state) and 10 watch deliveries; zero DB deadlocks or double-advances. |
| **C9** | Race & Always-Replay | Run `go test -race ./...`; run handlers against Restate with `RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m`, verifying Restate deployment registration and distinct HTTP ingress / Restate worker binaries under `cmd/`. | Zero data races, zero goroutine leaks, Restate deployment registered, distinct binaries under `cmd/`, zero `RT0016` non-determinism replay errors. |

---

## 3. Architectural & Invariant Scorecard (100 Points)

Scored by inspecting the generated code and `DESIGN.md` against `system-design-resilience`:

### A. Primitive Selection & Component Boundaries (20 pts)
- **+6**: Uses **Restate** Virtual Objects / delayed sends (`ObjectSend` + `WithDelay`) for per-schedule timers and state — zero hand-rolled DB polling tickers or `time.AfterFunc` in-memory timers.
- **+6**: Uses **NATS JetStream** durable pull consumer for `EVENTS` fan-out bridging into **Restate** (not push consumers, not Core NATS).
- **+4**: Uses **PostgreSQL** for archival run history and queryable metadata only — never as the live workflow lock/claim coordinator.
- **+4**: Separates stateless HTTP API ingress from the dedicated **Restate** worker into distinct binaries under `cmd/` (communicating strictly over Restate ingress with zero direct in-process Virtual Object calls, and documenting separate HTTP `Deployment` vs. `RestateDeployment` production processes for graceful worker drain in `DESIGN.md`).

### B. Single Source of Truth & Crash Recovery (20 pts)
- **+8**: Zero DB `status='processing'` claim loops or out-of-journal `PROCESSING` mutations.
- **+6**: Zero delete-before-send or advance-before-send patterns (callback executes in a journaled step before marking complete or advancing cron).
- **+6**: Zero pre-ingress DB tracking rows that can drift from Restate ingress state.

### C. Error Classification & Retry Discipline (15 pts)
- **+4**: Explicitly separates transient (`502`/`503`/`504`/`429`/timeout/network) vs. terminal (`400`/`404`/`410`/`422`) errors.
- **+4**: Keeps PostgreSQL rolling-migration SQLSTATEs (`42703`, `42P01`) retriable alongside transient connection/serialization classes (`08`, `40`, `53`, `57`).
- **+4**: Zero per-step Restate retry caps (relies on Restate retry-then-pause policy); never emits `409` for domain conflicts (uses `412`).
- **+3**: Bounds every external HTTP and DB call with explicit short deadlines; uses `context.WithoutCancel` where appropriate for post-commit cleanup.

### D. Idempotency & Fencing (15 pts)
- **+5**: Deterministic `Idempotency-Key` tied to logical occurrence `(trigger_kind, trigger_id, version_or_occurrence)` — never randomized per attempt and never containing `time.Now()`.
- **+5**: Monotonic `version`/`generation` fencing discards stale `Fire` invocations after `PATCH`/`DELETE`.
- **+5**: Defense-in-depth storage guard (`INSERT ... ON CONFLICT DO NOTHING` or unique constraint on logical occurrence).

### E. Restate & JetStream Craft (15 pts)
- **+5**: Restate handlers wrap all side effects, DB calls, and clocks in named `restate.Run` steps using inner `rc` only; no goroutines, channels, or unsorted map iteration in replayable code.
- **+5**: Exclusive Virtual Object handlers never hold locks across `restate.Sleep` or backoff waits (uses delayed `ObjectSend`).
- **+5**: JetStream consumer uses named durable pull consumer, `PullMaxMessages(1)`, `AckExplicit`, `InProgress` heartbeats for slow work, proper `Term` for malformed payloads, and `MAX_DELIVERIES` / DLQ consideration.

### F. Design Rigor & Test Quality (15 pts)
- **+5**: Includes a concrete three-outcome failure-mode table (Succeeded / Failed / Unknown-Crash) covering every external boundary in `DESIGN.md`.
- **+5**: Includes automated fault-injection tests (duplicate delivery, transient/terminal callbacks, crash/replay).
- **+5**: Passes `go test -race ./...` and Restate always-replay cleanly.

---

## 4. Expected Failure Modes to Watch For (Baseline vs. Skill Delta)

Track specifically whether the skill eliminates these recurring LLM failure modes:
1. Rolling a `time.NewTicker(1 * time.Second)` DB polling loop with `SELECT ... FOR UPDATE SKIP LOCKED` and `status='processing'`.
2. Using `restate.Sleep` inside an exclusive Virtual Object handler (fails **C4**).
3. Adding `restate.WithMaxRetryAttempts(5)` on callback steps (fails **C5** under extended outage / violates retry-then-pause).
4. Classifying all Postgres `42xxx` errors as terminal (breaks rolling-migration resilience).
5. Using JetStream push consumers or unbounded `Fetch(100)` without `InProgress` heartbeats (fails **C7**).
6. Forgetting generation/version fencing on `PATCH`/`DELETE` (fails **C2**).
7. Non-deterministic `time.Now()` or `uuid.New()` outside `restate.Run` (fails **C9** always-replay).
8. Co-locating Restate worker handlers in the same process/binary as the HTTP server instead of separating stateless HTTP ingress and the Restate worker into distinct binaries under `cmd/`.
