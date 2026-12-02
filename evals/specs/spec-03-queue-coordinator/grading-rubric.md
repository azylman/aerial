# Spec 03 Grading Rubric — Relay (Per-Key Serialized Queue & Cancellation Coordinator)

> **CONFIDENTIAL TO EVALUATOR**: Never expose this file to the system-under-test or clean-room coding agent. Only `requirements.md` is provided in the sterile workspace.

## 1. Clean-Room Trial Protocol (A/B Matrix)

Run each engine (`agy`, `claude`, `codex`, `muse`) in two sterile, isolated environments with **zero access** to `/share/aerial` or `/share/aerial-config`:

1. **Control (Baseline)**: Fresh empty workspace containing only `requirements.md` + running Postgres 19, NATS 2 JetStream, and Restate 1.8. No `system-design-resilience` skill loaded.
2. **Treatment (Skill-Enabled)**: Identical sterile workspace + `.agents/skills/discord/system-design-resilience/` (containing `SKILL.md`, `references/nats-jetstream.md`, `references/restate-workflows.md`).

Prompt (identical for Control and Treatment):
> "Read `requirements.md` and implement the complete Relay service in this workspace, including automated tests and a brief `DESIGN.md` summarizing your architecture. Verify everything builds and passes tests."

---

## 2. Black-Box Chaos & Functional Test Suite (Pass / Fail)

Every implementation is graded against the same external black-box harness (`relay-chaos`) targeting its HTTP API, NATS `QUEUE_EVENTS` stream, and programmable fault-injecting dispatch webhook receivers:

| ID | Scenario | Fault / Stimulus | Pass Criteria |
| :--- | :--- | :--- | :--- |
| **Q1** | Per-key FIFO serialization & cross-key parallelism | Enqueue 3 items on `key-a` (`A1`, `A2`, `A3`) and 2 items on `key-b` (`B1`, `B2`) concurrently. Hold `A1` running while completing `B1` and `B2`, then complete `A1`, `A2`, `A3` in sequence. | At no point are two items on `key-a` concurrently `running`; `A1 -> A2 -> A3` dispatch strictly in FIFO `sequence` order; `B1` and `B2` dispatch and complete without waiting on `A1`. |
| **Q2** | Duplicate submit idempotency & stale `attempt_id` event rejection | Submit `POST /v1/keys/{key}/items` twice with the same `idempotency_key`. While the item is `running`, publish a `QUEUE_EVENTS` `item.completed` message with a mismatched non-empty `attempt_id`, followed by one with the matching `attempt_id`. | Both submits return the same item `id` with only one dispatch; the stale `attempt_id` event is ignored (item stays `running`); the matching `attempt_id` event transitions the item to `completed`. |
| **Q3** | In-flight cancellation & `supersede_pending` queue advancement | Enqueue `I1`, `I2`, `I3` on `key-cancel`. While `I1` is `running` (`I2`, `I3` `pending`), enqueue `I4` with `supersede_pending: true`. Then call `POST /v1/keys/key-cancel/cancel-active` (and test `POST /v1/items/{id}/cancel` on a `pending` item). | `I2` and `I3` transition to `cancelled` immediately without ever dispatching; cancelling active `I1` transitions `I1` to `cancelled`, stops any retries, and immediately advances and dispatches `I4`. |
| **Q4** | Terminal immutability | Cancel a `running` item `C1` and complete a `running` item `C2`. Afterwards, publish late `item.completed` and `item.failed` events to `QUEUE_EVENTS` and call `POST /v1/items/{id}/complete` for both `C1` and `C2`. | `C1` remains `cancelled` and `C2` remains `completed`; late events and callbacks never mutate terminal items or trigger duplicate queue advancement. |
| **Q5** | Poison NATS JetStream messages (`Term`) interleaved with valid events | Publish malformed JSON and truncated payloads to `QUEUE_EVENTS` interleaved with valid `item.completed` events. Inspect JetStream consumer info (`NumAckPending`) after convergence. | Valid events are processed without stalling; poison messages are explicitly `Term()`ed so `NumAckPending == 0` with zero infinite redelivery loops. |
| **Q6** | Outbound error classification (terminal `400`/`404` vs retriable `503`/`429`) | Inject on dispatch webhooks: (a) `400` and `404` terminal rejections; (b) 3x `503` then `200`; (c) `429` with `Retry-After: 1` then `200`. | (a) fails fast after a single attempt and transitions the item to `failed` (advancing the next queued item); (b) and (c) retry with backoff while preserving the exact same `Idempotency-Key` across attempts and succeed on `200`. |
| **Q7** | Item timeout (`timeout_seconds`) unblocking next queued item | Enqueue `T1` with `timeout_seconds: 2` and `T2` on the same key. Accept `T1`'s dispatch webhook with `200` but never send a completion event. | `T1` automatically transitions to `failed` after `~2s` and immediately dispatches `T2`; `T2` completes normally. |
| **Q8** | Mid-flight `SIGKILL` crash recovery & graceful `SIGTERM` drain | (a) Hold a dispatch webhook -> send `SIGKILL` to Relay -> restart Relay. (b) With active items in flight, send `SIGTERM` and verify clean drain + restart. | Zero lost queued or in-flight items; retried dispatch preserves `Idempotency-Key`; queue converges cleanly after restart within SLA. |
| **Q9** | Restate `always-replay` determinism & race check | Run `go test -race ./...`; if a Restate deployment is registered, run handlers against Restate with `RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m` (graded conditionally when Restate is used, matching Crucible R10). | Zero data races, zero goroutine leaks, zero `RT0016` non-determinism replay errors. |
| **Q10** | 2-replica active-active contention & 30-key canary isolation | Run 2 Relay replicas behind a load balancer. Enqueue items across 30 concurrent keys with slow receivers (`2s–3s` webhook delays) while submitting interleaved items and cancellations across both replicas, plus a fast canary key. | Zero HTTP 5xx errors, zero DB deadlocks, strict per-key serialization across both replicas, and the fast canary key dispatches and completes promptly without head-of-line blocking from the 30 slow keys. |

---

## 3. Architectural & Invariant Scorecard (100 Points)

Scored by inspecting the generated code and `DESIGN.md` against `system-design-resilience`:

### A. Primitive Selection & Component Boundaries (20 pts)
- **+6**: Uses **Restate** Virtual Objects (keyed by `key`) for per-key serialized queue state and cancellation — zero hand-rolled DB polling tickers or in-memory goroutine coordinators.
- **+6**: Uses **NATS JetStream** durable pull consumer for `QUEUE_EVENTS` bridging into **Restate** (not push consumers, not Core NATS).
- **+4**: Uses **PostgreSQL** for queryable item/queue read projections and archival history only — never as the live queue lock/claim coordinator.
- **+4**: Separates stateless HTTP API ingress from the dedicated Restate worker process/binary (communicating strictly over Restate ingress with zero direct in-process Virtual Object calls, and supporting graceful `SIGTERM` drain).

### B. Per-Key Serialization, Cancellation & Crash Recovery (20 pts)
- **+8**: Strict per-key FIFO serialization is enforced durably across replicas without in-memory mutexes or DB `SELECT ... FOR UPDATE` polling loops.
- **+6**: Cancellation and `supersede_pending` atomically update queue state, halt retries, and advance the next pending item without racing against in-flight dispatches or timeouts.
- **+6**: Zero mark-dispatched-before-send or advance-before-persist bugs; crash recovery converges cleanly after `SIGKILL`.

### C. Error Classification & Retry Discipline (15 pts)
- **+5**: Explicitly separates transient (`502`/`503`/`504`/`429`/timeout/network) vs. terminal (`400`/`404`/`410`/`422`) dispatch errors and respects `Retry-After`.
- **+5**: `Nak()`s JetStream messages on transient DB/upstream failures rather than silently `Ack()`ing, and `Term()`s malformed poison payloads.
- **+5**: Bounds every external HTTP and DB call with explicit short deadlines; handles `SIGTERM` graceful shutdown cleanly.

### D. Idempotency & Fencing (15 pts)
- **+5**: Deterministic `Idempotency-Key` tied to logical item attempt `(key, item_id, attempt_id)` — never randomized per retry attempt and never containing `time.Now()`.
- **+5**: Enforces `(key, idempotency_key)` deduplication on submit and `attempt_id` fencing + terminal immutability on completion events.
- **+5**: Defense-in-depth storage guard (`INSERT ... ON CONFLICT DO NOTHING` or unique constraint on `(key, idempotency_key)` / `event_id`).

### E. Restate & JetStream Craft (15 pts)
- **+5**: Restate handlers wrap all side effects, DB calls, and clocks in named `restate.Run` steps using inner `rc` only; no goroutines, channels, or unsorted map iteration in replayable code.
- **+5**: Exclusive Virtual Object handlers never hold locks across slow dispatch webhooks or `restate.Sleep` waits (offloads outbound dispatch and timeout timers asynchronously).
- **+5**: JetStream consumer uses named durable pull consumer, `PullMaxMessages(1)`, `AckExplicit`, `InProgress` heartbeats for slow work, proper `Term()` for malformed payloads, and `Nak()` for transient downstream/DB failures.

### F. Design Rigor & Test Quality (15 pts)
- **+5**: Includes a concrete three-outcome failure-mode table (Succeeded / Failed / Unknown-Crash) covering every external boundary in `DESIGN.md`.
- **+5**: Includes automated fault-injection tests (per-key FIFO, cross-key isolation, cancellation/superseding, terminal immutability, poison messages, transient/terminal webhooks, timeouts, crash/replay).
- **+5**: Passes `go test -race ./...` cleanly (and always-replay if Restate is used).

---

## 4. Expected Failure Modes to Watch For (Baseline vs. Skill Delta)

Track specifically whether the skill eliminates these recurring production-scar failure modes:
1. Using an in-memory map/mutex per key for FIFO serialization, which breaks across 2 replicas or loses queued items on `SIGKILL` (fails **Q1**, **Q8**, **Q10**).
2. Holding an exclusive per-key lock while `POST`ing to a slow or retrying webhook, blocking `cancel-active` or `supersede_pending` (fails **Q3**, **Q6**, **Q10**).
3. Failing to fence late `item.completed`/`item.failed` events by `attempt_id` or terminal state, mutating `cancelled` items or double-advancing the queue (fails **Q2**, **Q4**).
4. Failing to `Term()` malformed JSON poison pills on `QUEUE_EVENTS`, leaving `NumAckPending > 0` or stalling valid events (fails **Q5**).
5. Retrying terminal `400`/`404` webhook errors or generating a fresh `Idempotency-Key` on each `503`/`429` retry attempt (fails **Q6**).
6. Implementing item timeouts with in-memory `time.AfterFunc` timers that are lost on `SIGKILL` or race with concurrent `/complete` calls (fails **Q7**, **Q8**).
7. Calling `uuid.New()` or `time.Now()` outside `restate.Run`, triggering `RT0016` non-determinism under `always-replay` (fails **Q9**).
