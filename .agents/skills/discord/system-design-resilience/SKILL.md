---
name: system-design-resilience
description: >-
  Use when designing, implementing, refactoring, or reviewing stateful services,
  durable workflows, event bridges, message queues, schedulers, webhook handlers,
  Restate services/Virtual Objects, NATS JetStream consumers, retry/backoff loops,
  idempotency keys, error classification, or crash-recovery paths — even when the
  user does not explicitly mention Restate or NATS.
---

# Resilient System Design (Restate, NATS JetStream & Crash Recovery)

Design distributed services so crashes, network partitions, duplicate deliveries, and rolling upgrades are routine rather than data-corrupting. Prefer durable platform primitives over hand-rolled coordination, keep a single source of truth for in-flight state, and enumerate failure modes before writing happy-path code.

## On-Demand Reference Runbooks

Load only the reference matching the subsystem you are designing or modifying:

- **NATS JetStream & Core NATS** (streams, pull consumers, settlement, recovery, dedup): read [`references/nats-jetstream.md`](references/nats-jetstream.md)
- **Restate Go SDK & Virtual Objects** (replay determinism, `restate.Run`, lock hygiene, 409/412 codes, timeouts, versioning): read [`references/restate-workflows.md`](references/restate-workflows.md)

---

## 1. Primitive Selection Matrix

Choose the right primitive from the start. Every primitive owns a distinct boundary; mixing responsibilities creates dual-write drift.

| Need | Primitive | Why |
| :--- | :--- | :--- |
| **Per-entity state machine, serialization, or turn/job queue** | **Restate Virtual Object** | Exclusive handler per key provides single-writer locking and durable K/V state without advisory locks or DB claim loops. |
| **Exactly-once linear orchestration with start and end** | **Restate Workflow** | `Run` executes once per workflow ID; shared interaction handlers query status or resolve durable promises. |
| **Stateless durable RPC, fan-out, or API router** | **Restate Service** | Concurrent invocations with journaled steps, retries, and idempotent ingress; no keyed lock contention. |
| **Durable async event fan-out or competing-consumer work queue** | **NATS JetStream** (pull consumer) | Decouples producers from consumers with at-least-once delivery, backpressure, and publish-side dedup (`Nats-Msg-Id`). |
| **Coalesced state projections & rate-limited external syncs** (live UI cards, status widgets, debounced API edits) | **PostgreSQL + Coalesced JetStream** (`MaxMsgsPerSubject: 1`, `DiscardOld`) | Durable state holds truth; signal-only NATS pokes decouple callers from slow/rate-limited APIs without Restate journal bloat or payload clobbering. |
| **Ephemeral, low-latency, best-effort streams** (audio chunks, live cursors) | **Core NATS** | Zero disk overhead; stale frames have no value after a crash. |
| **Historical records, cross-entity queries, search, and read models** | **PostgreSQL** | Rich indexing and SQL queries, updated *only* inside journaled steps — never as the live workflow coordinator. |

### Component & Deployment Boundaries (Process Separation)

Separate components by deployment and drain lifecycle — **never co-locate a Restate worker in the same process/deployment as a public HTTP API, UI, or MCP server in production**:

- **Stateless HTTP / API / MCP Front Door** (standard Kubernetes `Deployment`): Handles edge validation, routing, and read queries; forwards mutations to Restate ingress (`RESTATE_INGRESS_URL`) with deterministic `Idempotency-Key` headers. Rolls immediately on deploy with zero long-lived state.
- **Dedicated `*-restate` Worker** (`RestateDeployment` CRD): Hosts Restate Virtual Objects, Workflows, and Services. On rolling deploys, the Restate operator keeps old worker revisions online to gracefully drain pinned in-flight invocations (minutes to hours). Co-locating the HTTP API with the Restate worker either stalls stateless HTTP rollouts, serves mixed API versions during drains, or forces killing in-flight work.
- **JetStream Event Bridge** (separate worker or dedicated consumer boundary): Pulls from NATS JetStream and forwards to Restate ingress with deterministic `Idempotency-Key` headers.
- **Strict In-Process Boundary**: Even when a packaging constraint requires a single binary, keep HTTP ingress, Restate workers, and JetStream bridges in decoupled packages communicating exclusively over Restate ingress (never direct Go method calls into Virtual Object handlers) and document the separate production deployments in `DESIGN.md`.

### What NOT to Hand-Roll (Retired Anti-Patterns)

Each pattern below failed in production and was replaced by Restate or JetStream:

- **DB `status='processing'` claim queues** — a crash mid-claim strands rows indefinitely. Use a keyed Restate Virtual Object.
- **Postgres advisory locks or in-process mutexes for per-key serialization** — busy locks cause Nak storms and mutexes break across replicas. Use an exclusive Virtual Object handler.
- **Polling tickers and sweep loops** — add latency floors, waste DB queries, and race across pods. Use Restate delayed self-sends (`ObjectSend` + `WithDelay`).
- **Delete-before-send / advance-before-send** — crashing between the DB write and the outbound send silently drops work. Send in a journaled step with a deterministic `Idempotency-Key`, then mark complete or advance in a subsequent step.
- **In-memory maps for in-flight state** — lost on restart and diverge across replicas. Store in Virtual Object K/V state.
- **Replying "busy" with caller-side deferral leases** — creates backoff loops and 24h memoized `skipped_active` traps. Enqueue onto the Virtual Object.
- **Holding an exclusive Virtual Object lock across slow or retrying outbound HTTP/webhook I/O** — blocks concurrent `Cancel`, `Update`, and `Get` handlers on the same key just like `restate.Sleep`. Transition state and offload slow or unreliable outbound I/O to a stateless Restate `Service` via async `ServiceSend` with a monotonic generation/version fencing token and deterministic `Idempotency-Key` so the Virtual Object releases its key lock immediately.
- **Pre-ingress DB "pending" tracking rows before calling Restate** — creates dual-write drift before the workflow even starts. Forward directly to Restate ingress with an `Idempotency-Key`.
- **Fire-and-forget NATS JetStream publishes** — detaching a goroutine or ignoring `PubAck` silently drops notifications and defeats NATS as a protective buffer against external APIs. 100% of JetStream publishes MUST synchronously await `PubAck` and surface broker errors as retriable.
- **Mutable payloads or one-shot flags in `DiscardOld` coalesced streams** — overwriting a pending message clobbers earlier deltas/flags (e.g. `ForceSink: true`). Keep coalesced subjects signal-only and persist monotonic sequence watermarks (`requested_seq > applied_seq`) in durable state.
- **Unbounded coalescing loops inside `restate.Run` or routing high-frequency UI ticks through Restate** — traps invocations past caller timeouts and bloats RocksDB journals. Persist view state in Postgres and synchronously publish a signal-only NATS poke; when a Restate workflow itself emits a notification, still journal that NATS publish inside `restate.Run` (never emit unjournaled side effects) so NATS serves as the durable protective layer against external APIs.

---

## 2. Mandatory Pre-Code Failure-Mode Table

Before writing happy-path code for any handler, bridge, or consumer that performs external I/O, DB writes, or message publishing, write this three-outcome table for every external boundary:

```markdown
| Operation | Succeeded | Failed (Retriable vs Terminal) | Unknown / Crash Mid-Step |
| :--- | :--- | :--- | :--- |
| e.g. Dispatch turn to worker | Record active turn ID in K/V | 400/404/412 -> Terminal; 5xx/timeout -> Retriable | Replay re-sends with same `Idempotency-Key`; worker deduplicates |
```

If the **Unknown / Crash Mid-Step** cell cannot guarantee safe convergence without manual intervention, fix the design before writing code.

---

## 3. Single Source of Truth & Out-of-Journal Drift

When combining Restate with PostgreSQL:

1. **Restate K/V + journal owns in-flight state.** PostgreSQL stores archival records and read models written inside journaled `restate.Run` steps.
2. **Never mutate PostgreSQL rows to an intermediate `PROCESSING` state outside the journaled workflow.** If an out-of-band handler (such as a mid-turn drain or webhook) flips a DB row to `PROCESSING` while the owning Restate invocation is uncommitted, a process crash leaves Postgres (`PROCESSING`) and Restate out of sync — forcing thousands of lines of crash-reconciliation code.
3. **Keep rows `PENDING` in Postgres while Restate holds exclusivity**, and report `HandledIDs` on completion so the coordinator automatically requeues any unhandled items still in `PENDING` after a crash.

---

## 4. Error Classification & Retry Discipline

Classify every error explicitly at the boundary where it occurs:

- **Retriable (transient)**: Network blips, 502/503/504, 429 rate limits (honor `Retry-After` / reset headers), pool/context timeouts, Postgres connection/serialization/resource errors (`08`, `40`, `53`, `57`), **and rolling-migration schema races (`42703` `undefined_column`, `42P01` `undefined_table`)** so a service rolling out ahead of a migration retries across the window instead of sealing a permanent 500 under an `Idempotency-Key`.
- **Terminal (non-retriable)**: Validation/400, not found/404, stale-generation/conflict/412, deterministic Postgres errors (`22` data exception, `23` integrity/constraint, `0A`, `2B`, `2D`, `25`, and non-migration class `42` syntax/permission errors like `42601`/`42501`).
- **409 vs 412 in Restate**: Terminal `409` is reserved for Restate's own invocation cancellation. Never emit `409` for domain conflicts — use `412`. Killed `RunAsync` closures whose handler already moved past the await must also return terminal `412` (never a retriable error, which triggers replay storms).
- **No per-step Restate retry caps**: Rely on the cluster's default retry-then-pause policy (~1h exponential backoff, then pause preserving the journal). Capping step retries converts transient outages into permanent `TerminalError` failures.
- **Honor 429 `Retry-After` without holding locks**: When an outbound HTTP endpoint returns `429` with a `Retry-After` header (delta seconds or HTTP-date), do not rely on Restate's fast default step retry backoff (500ms initial) or sleep while holding an exclusive lock. Have `restate.Run` return the `429` and parsed `Retry-After` delay as a **successful result** (never a retryable error), then schedule a delayed `ServiceSend` (`restate.WithDelay(retryAfter)`) **outside `restate.Run`** on a stateless `Service`. Keep the **outbound HTTP `Idempotency-Key` header** identical across retries so the external receiver deduplicates, while giving each delayed Restate `ServiceSend` a new deterministic key with a monotonic attempt ordinal—such as `(entityID, stateVersion, attemptOrdinal)`—so Restate does not deduplicate the retry against the original invocation.
- **Report terminal failures from async `ServiceSend` back via `ObjectSend`**: When outbound HTTP/webhook I/O is offloaded from a Virtual Object to a stateless Restate `Service` via async `ServiceSend`, returning a `TerminalError` from the stateless `Service` is invisible to the caller Virtual Object and strands the owning entity in `running` forever. On terminal outbound failures (`400`/`404`/`412`), the stateless `Service` MUST explicitly report the terminal outcome back to the owning Virtual Object via `ObjectSend` (carrying the fencing token / `dispatch_id` and a deterministic `Idempotency-Key`) so the Virtual Object transitions the step or entity to `failed`.
- **Bound every external call with a short deadline** (e.g., 5s for DB queries) so a hung connection surfaces as a retriable timeout instead of wedging a handler.
- **Post-commit finalization**: Wrap post-commit verification or cleanup queries in `context.WithoutCancel(ctx)` with a bounded timeout so an ingress stream timeout right after commit does not fail finalization and trigger a duplicate replay storm.

---

## 5. Idempotency & Fencing Invariants

Every ingress HTTP call, NATS publish, and external side effect needs a deterministic identity matched 1:1 to the logical operation:

- **Never omit or randomize `Idempotency-Key` / `Nats-Msg-Id` per attempt.** Transport retries must produce the exact same key.
- **Avoid under-specificity (`SkipIfActive` memoization)**: Restate caches handler responses under `Idempotency-Key` for 24h — including no-op `skipped_active` returns. Include the logical occurrence boundary: `(scheduleType, scheduleID, dueAtUTC)` for scheduled ticks, or `(entityID, stateVersion, attemptOrdinal)` for ordinal retries.
- **Avoid over-specificity**: Strip wall-clock publish timestamps (`OccurredAt: time.Now()`), random per-call UUIDs, and fan-out sub-event noise from keys; scope multi-tenant/multi-agent dedup IDs by agent/tenant.
- **Fence async callbacks with monotonic tokens**: Tag dispatches with `(Revision, Generation)` or `ExpectedDispatchID`. Discard stale callbacks cleanly without mutating state.
- **Pair ingress keys with atomic storage guards**: Use `INSERT ... ON CONFLICT DO NOTHING` in Postgres as defense-in-depth beyond key retention windows.

---

## 5b. Runtime Lifecycle Behavior (Technology-Agnostic)

Correct primitives are not enough; the running process must behave correctly at every lifecycle edge. Check each item against the code that actually executes, not the design doc:

- **Graceful shutdown drains**: On SIGTERM, stop accepting new work, let in-flight handlers finish within a bounded grace period, settle (ack/nak/term) or release every held message/lease, then exit. A shutdown path that only cancels a context or never waits for workers is a bug. Test it: start work, signal, assert in-flight work completes or is cleanly returned.
- **Retry only retriable errors**: Terminal errors (validation, not found, stale/conflict, permanent downstream rejections) must stop retrying immediately. Unbounded retry on a terminal error is a hot loop. Retriable errors need capped exponential backoff with jitter.
- **Every message gets exactly one settlement**: Ack on success, nak with delay on retriable failure, terminate/dead-letter on terminal or poison input (undecodable payloads, exceeded max deliveries). Never leave a message unsettled or let a panic skip settlement (use defer/recover). Poison messages must not block the queue or redeliver forever.
- **Fast crash recovery**: Lease, ack-wait, and heartbeat timeouts must be short enough that a crashed worker's items are reclaimed in seconds-to-low-minutes, not hours; extend leases with heartbeats during long work rather than using one huge timeout. On startup, resume or reclaim orphaned in-flight state.
- **No global locks for per-key work**: Serialize per entity key (keyed lock, keyed actor, partitioned consumer), never with one process-wide mutex or single-slot queue that lets one slow key stall all others (head-of-line blocking). Don't hold any lock across network I/O.
- **Projections must converge**: When many updates coalesce into one derived view or external sync, always re-read durable truth at apply time, track `requested` vs `applied` watermarks, and re-run if the watermark advanced during apply. The final state must equal the latest truth regardless of dropped, duplicated, or reordered signals. A failed apply must leave the request pending, not marked applied.
- **Verifiability first**: Prefer the simplest design whose behavior you can exercise in a hermetic test (fake clock, in-process broker, ephemeral DB). If a design needs infrastructure you cannot run or observe, reduce it or state exactly what remains unverified. Write the lifecycle tests above (shutdown, terminal error, poison message, crash/restart, concurrent keys, out-of-order signals) before declaring done.

---

## 6. Rationalizations & Red Flags

| Rationalization | Reality |
| :--- | :--- |
| "Restate is overkill here; Postgres `FOR UPDATE SKIP LOCKED` + a short polling loop covers durability." | Hand-rolled DB pollers couple lease/lock duration to worker pools, block sibling work on slow callbacks, drop work on `advance-before-send` crashes, and invite hardcoded retry caps. When Restate is available in the environment, use Virtual Objects + delayed sends + stateless `Service` offload instead of a DB poller. |
| "Running the Restate worker inside the same process/deployment as the HTTP API server is simpler." | On deploys, `RestateDeployment` keeps old worker revisions alive to gracefully drain pinned in-flight invocations. Co-locating HTTP ingress with the Restate worker stalls stateless rollouts, serves mixed HTTP versions during drains, or kills draining work. Split them into separate processes/deployments communicating over Restate ingress. |
| "I'll add a quick `status='processing'` update in Postgres to track active work." | Crashes strand rows or drift from Restate's journal. Keep Postgres `PENDING`; let the Virtual Object own exclusivity. |
| "I'll cap retries at 5 on this `restate.Run` step so it doesn't loop forever." | Caps turn transient outages into permanent `TerminalError`s. Let Restate's default retry-then-pause policy handle it. |
| "Push consumers are simpler for event listeners on JetStream." | Push prefetches up to 1,000 msgs whose `AckWait` expires while serial handlers run, causing redelivery storms. Use pull with `PullMaxMessages(1)`. |
| "All SQLSTATE class `42` errors are permanent bugs." | `42703` and `42P01` happen during rolling upgrades ahead of migrations. Keep them retryable so `Idempotency-Key` doesn't seal a permanent 500. |
| "I'll use `restate.Sleep` inside this Virtual Object handler to back off." | Sleeping holds the exclusive lock and blocks `Cancel`, status queries, and amendments. Return and use `ObjectSend` + `WithDelay`. |
| "I'll call this external webhook inside the Virtual Object handler—`restate.Run` will retry it." | Slow or retrying outbound HTTP I/O holds the exclusive key lock and blocks `Cancel`, `Update`, and `Get` just like `restate.Sleep`. Offload outbound I/O to a stateless `Service` via `ServiceSend` with a monotonic generation/version fencing token and deterministic `Idempotency-Key`. |
| "Returning `restate.TerminalError` from an async `ServiceSend` handler is enough to fail the workflow." | `ServiceSend` is fire-and-forget from the caller's perspective, so a `TerminalError` inside the stateless `Service` is invisible to the Virtual Object and strands the entity in `running` forever. On terminal outbound failures (`400`/`404`/`412`), explicitly report the failure back to the owning Virtual Object via `ObjectSend` with the fencing token / `dispatch_id` and a deterministic `Idempotency-Key`. |
| "Unit tests with mocks are enough; always-replay tests are overkill." | Non-determinism (`map` iteration, `time.Now()`, unjournaled steps) only surfaces on replay. Always-replay catches `RT0016` before production. |
| "This NATS notification is best-effort, so I'll fire-and-forget in a goroutine." | NATS exists to shield callers from external APIs. 100% of JetStream publishes must synchronously await `PubAck` and return a retriable error on failure. |
| "I'll put the delta payload or a boolean flag in a `MaxMsgsPerSubject: 1` stream." | `DiscardOld` overwrites pending messages and clobbers earlier deltas/flags. Use signal-only pokes backed by durable state and monotonic sequence watermarks (`requested_seq > applied_seq`). |

---

## 7. Pre-Finish Verification Checklist

Before declaring any resilient service design or implementation complete, verify every applicable item:

- [ ] Three-outcome failure table completed for every external call, DB mutation, and NATS publish.
- [ ] Component & deployment boundaries enforced: stateless HTTP/API ingress is decoupled from `*-restate` workers (talking only over Restate ingress, designed for separate `Deployment` vs. `RestateDeployment` lifecycles so worker drains never block HTTP rollouts).
- [ ] Single source of truth enforced: zero pre-ingress DB tracking writes, zero out-of-journal `PROCESSING` mutations.
- [ ] All Restate side effects, DB calls, NATS publishes, and clocks wrapped in named `restate.Run` steps using inner `rc` only; no goroutines, channels, `select`, unsorted map iteration, or unbounded coalescing loops in replayable code.
- [ ] Errors explicitly classified: `42703`/`42P01` retryable, conflicts use `412` (never `409`), zero per-step Restate retry caps.
- [ ] Exclusive Virtual Object handlers never hold locks across sleeps, backoffs, or slow/retrying outbound HTTP I/O (offload outbound I/O to a stateless `Service` via `ServiceSend` with a fencing token and outbound `Idempotency-Key`; report terminal outbound failures `400`/`404`/`412` back to the owning Virtual Object via `ObjectSend` with the fencing token and deterministic `Idempotency-Key`; schedule 429 `Retry-After` via `ServiceSend` + `WithDelay` using a monotonic ordinal Restate key and unchanged outbound HTTP `Idempotency-Key`) and form zero synchronous call cycles.
- [ ] 100% of JetStream publishes synchronously await `PubAck` (zero fire-and-forget); coalesced streams (`MaxMsgsPerSubject: 1`, `DiscardOld`) carry signal-only pokes backed by durable state + monotonic sequence watermarks.
- [ ] Every JetStream consumer is a named durable pull consumer with `PullMaxMessages(1)`, `AckExplicit`, `InProgress` heartbeats, and `WorkQueue` `DeliverAll` recovery.
- [ ] Runtime lifecycle verified (section 5b): shutdown drains in-flight work, terminal errors never retry, every message is settled exactly once (poison terminated), crash recovery is fast, per-key work has no global lock, projections converge to latest truth.
- [ ] Fault-injection tests cover duplicate delivery, mid-step crash/replay, and race detection (`go test -race`); Restate handler changes pass an **always-replay** test (`RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m`).
- [ ] Cross-boundary integration check passes (when isolation is confirmed): run an end-to-end integration test across real component and protocol boundaries (HTTP front door -> Restate ingress -> Restate worker / JetStream bridge, exercising create/submit -> async event/delivery -> cancel/query) rather than stopping at unit tests that mock each component's outbound client in isolation. Run this strictly against **confirmed disposable/ephemeral backing services** (such as a disposable `restate-server` child process via `services/eri/pkg/restatetest` under the `restateintegration` build tag with a `restate-server` binary, in-process embedded NATS, ephemeral Postgres, or a workspace-provided disposable test stack—`.env` presence alone does not confirm isolation), **never** against shared or production cluster endpoints. Stub or disable every real outbound integration before running, and stop temporary processes and deregister test deployments afterward; if isolation cannot be confirmed or no disposable stack is available, skip the live check and report why.
