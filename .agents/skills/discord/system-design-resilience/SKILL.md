---
name: system-design-resilience
description: >-
  TRIGGER — read FIRST when designing, implementing, extending or adding features
  to an existing service, refactoring, reviewing, answering architecture questions,
  proposing fixes, or comparing design options for stateful services, orchestrators,
  DAG or pipeline executors, HTTP APIs backed by Postgres/NATS/Restate, async batch
  or background jobs, background workers, live status projections, multi-replica
  distributed services, durable workflows, event bridges, message queues, schedulers,
  webhook handlers, outbound webhook delivery or webhook subscriptions, Restate
  services/Virtual Objects, NATS JetStream consumers, retry/backoff loops,
  idempotency keys, error classification, or crash-recovery paths — load this skill
  before writing code even if you have already started exploring the codebase or
  when the user does not explicitly mention Restate or NATS.
---

# Resilient System Design (Restate, NATS JetStream & Crash Recovery)

**Load first, then code:** read `references/runtime-behavior-checklist.md` before writing any service code, and re-check its pre-finish verification checklist against your finished work.

Design distributed services so crashes, network partitions, duplicate deliveries, and rolling upgrades are routine rather than data-corrupting. Prefer durable platform primitives over hand-rolled coordination, keep a single source of truth for in-flight state, and enumerate failure modes before writing happy-path code.

## Settle Before Writing Code

Record each answer in the design document:

1. **What is the coordination model?** Match the primitive to the workload rather than defaulting to whatever runtime is present. Only classify work as independent, stateless work items (durable JetStream pull consumer) when each item is single-pass fire-and-complete with no concurrent external mutations (no cancel/update endpoints racing async delivery or callbacks). Whenever an entity has durable lifecycle transitions (`pending -> completed | failed | cancelled`) with concurrent external operations (such as `Cancel` or updates racing async delivery, conflict arbitration, terminal-state stickiness, or durable retries), multi-step dependencies, cross-replica exclusivity, or durable timers and a Restate runtime is provisioned (check process env, env files, and stack manifests), it IS stateful coordination — build it on a keyed Restate Virtual Object + stateless Restate `Service` offload (section 1), even when extending an existing Postgres + NATS service or when requirements are silent about Restate.
2. **Who consumes each event stream?** If the service must react to events on a stream, a named durable pull consumer has to exist on it, with Restate or without. Publishing to the stream while driving reactions only from database rows or direct calls leaves other producers' events and poison messages unhandled.
3. **Can one slow destination delay others?** Bound in-flight calls per tenant and destination, and size total capacity from those bounds (runtime checklist section 5).
4. **What resumes work after a killed process?** Name the mechanism and its worst-case delay, then prove it with SIGKILL.

## On-Demand Reference Runbooks

Load only the reference matching the subsystem you are designing or modifying:

- **NATS JetStream & Core NATS** (streams, pull consumers, settlement, recovery, dedup): read [`references/nats-jetstream.md`](references/nats-jetstream.md)
- **Runtime behavior under chaos** (SIGTERM drain, SIGKILL recovery SLA, error-classification matrix, JetStream Ack/Term/Nak settlement, per-key isolation, coalesced-projection convergence, live verification): read [`references/runtime-behavior-checklist.md`](references/runtime-behavior-checklist.md) — load this for **every** service with a consumer, worker, or timer, regardless of backing technology
- **Restate Go SDK & Virtual Objects** (replay determinism, `restate.Run`, lock hygiene, 409/412 codes, timeouts, versioning): read [`references/restate-workflows.md`](references/restate-workflows.md)

---

## 1. Primitive Selection Matrix

**Match the primitive to the coordination model, even when multiple runtimes are provisioned in the environment.**

- **Stateful coordination with Restate provisioned:** Whenever an entity has durable lifecycle transitions (`pending -> completed | failed | cancelled`) with concurrent external operations (such as `Cancel` or updates racing async delivery, conflict arbitration, terminal-state stickiness, or durable retries), multi-step dependencies, cross-replica exclusivity, or durable timers and Restate is provisioned (`RESTATE_INGRESS_URL` / `RESTATE_ADMIN_URL` or platform stack), it IS stateful coordination — build it on Restate (keyed Virtual Objects, Workflows, stateless `Service` offload, delayed sends, and a dedicated `*-restate` worker separated from HTTP ingress) instead of Postgres claim queues, advisory locks, or polling tickers, even when `requirements.md` leaves backing-service choice open or when extending an existing Postgres + NATS service. Restate Virtual Objects and Workflows own durable state and emit async notifications via journaled `restate.Run` steps or one-way `ServiceSend` awaiting `PubAck` — never via a Postgres relay table or polling loop.
- **Independent, stateless work items & event ingestion:** Only classify work as independent, stateless work items when each item is single-pass fire-and-complete with no shared per-key state and no concurrent external mutations (no cancel/update endpoints racing async delivery or callbacks). For those workloads, HTTP ingress publishes directly to NATS JetStream awaiting synchronous `PubAck` (`202` on ack, retriable `503` if NATS is unavailable) with deterministic `Nats-Msg-Id` deduplication; workers consume via a shared named durable pull consumer with bounded concurrency, `NakWithDelay`, `Term`, and short `AckWait` + `InProgress` heartbeats, even if Restate is provisioned. Do not put a Postgres table or polling relay in front of JetStream.
- **Coalesced latest-state projections:** When intermediate updates should collapse to the newest committed truth, commit durable truth to PostgreSQL (advancing `requested_seq`) and synchronously publish a signal-only `DiscardOld` (`MaxMsgsPerSubject: 1`) JetStream poke awaiting `PubAck` rather than routing high-frequency updates through Restate journals. Return success once Postgres commits (never `503` after commit), and run a startup plus bounded periodic reconciliation scan over rows where `requested_seq > applied_seq` so any poke lost to a crash or broker outage still converges.
- **When no Restate runtime is provisioned:** Use durable JetStream pull consumers (direct publish awaiting `PubAck`) for work queues and event pipelines, and Postgres transactions with leased claims, durable deadlines, and startup plus bounded periodic reconciliation for undelivered effects only when durable stateful coordination is genuinely required without Restate.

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

Separate components by binary, deployment, and drain lifecycle — **never co-locate a Restate worker in the same process/deployment as a public HTTP API, UI, or MCP server in production**, and ship separate `cmd/` binaries/processes for Go services with a Restate worker (e.g., `cmd/<service>-api` for the stateless HTTP/API front door and `cmd/<service>-restate` or `cmd/<service>-worker` for the dedicated Restate worker) so each deploys and drains independently:

- **Stateless HTTP / API / MCP Front Door** (standard Kubernetes `Deployment`, e.g. `cmd/<service>-api`): Handles edge validation, routing, and read queries; forwards mutations to Restate ingress (`RESTATE_INGRESS_URL`) with deterministic `Idempotency-Key` headers. Rolls immediately on deploy with zero long-lived state.
- **Dedicated `*-restate` Worker** (`RestateDeployment` CRD, e.g. `cmd/<service>-restate` or `cmd/<service>-worker`): Hosts Restate Virtual Objects, Workflows, and Services. On rolling deploys, the Restate operator keeps old worker revisions online to gracefully drain pinned in-flight invocations (minutes to hours). Co-locating the HTTP API with the Restate worker either stalls stateless HTTP rollouts, serves mixed API versions during drains, or forces killing in-flight work.
- **JetStream Event Bridge** (separate worker or dedicated consumer boundary): Pulls from NATS JetStream and forwards to Restate ingress with deterministic `Idempotency-Key` headers.
- **Strict Single-Binary Exception**: Only combine components into one binary when an explicit packaging constraint forbids multiple binaries — never collapse HTTP ingress and the Restate worker into one `cmd/` binary out of convenience. Even under an explicit single-binary constraint, keep HTTP ingress, Restate workers, and JetStream bridges in decoupled packages communicating exclusively over Restate ingress (never direct Go method calls into Virtual Object handlers) and document the separate production deployments in `DESIGN.md`.

### What NOT to Hand-Roll (Retired Anti-Patterns)

Each pattern below failed in production and was replaced by Restate or JetStream. Where no Restate runtime is provisioned, short heartbeat-renewed claims and durable-deadline scans are legitimate; the delete-before-send and publish rules still hold:

- **DB `status='processing'` claim queues** — a crash mid-claim strands rows indefinitely. Use a keyed Restate Virtual Object.
- **Postgres advisory locks or in-process mutexes for per-key serialization** — busy locks cause Nak storms and mutexes break across replicas. Use an exclusive Virtual Object handler.
- **Polling tickers and sweep loops** — add latency floors, waste DB queries, and race across pods. Use Restate delayed self-sends (`ObjectSend` + `WithDelay`).
- **Delete-before-send / advance-before-send** — crashing between the DB write and the outbound send silently drops work. Send in a journaled step with a deterministic `Idempotency-Key`, then mark complete or advance in a subsequent step.
- **In-memory maps for in-flight state** — lost on restart and diverge across replicas. Store in Virtual Object K/V state.
- **Replying "busy" with caller-side deferral leases** — creates backoff loops and 24h memoized `skipped_active` traps. Enqueue onto the Virtual Object.
- **Holding an exclusive Virtual Object lock across slow or retrying outbound HTTP/webhook I/O** — blocks concurrent `Cancel`, `Update`, and `Get` handlers on the same key just like `restate.Sleep`. Transition state and offload slow or unreliable outbound I/O to a stateless Restate `Service` via async `ServiceSend` with a monotonic generation/version fencing token and deterministic `Idempotency-Key` so the Virtual Object releases its key lock immediately.
- **Pre-ingress DB "pending" tracking rows before calling Restate** — creates dual-write drift before the workflow even starts. Forward directly to Restate ingress with an `Idempotency-Key`.
- **Fire-and-forget NATS JetStream publishes** — detaching a goroutine or ignoring `PubAck` silently drops notifications and defeats NATS as a protective buffer against external APIs. 100% of JetStream publishes MUST synchronously await `PubAck` and surface broker errors as retriable. Stateless HTTP ingestion waits for `PubAck` with a short deadline and returns `503` on failure, Restate-backed mutations hand publishing to a one-way `ServiceSend` so the public request does not wait on the broker, and coalesced projections return after the Postgres commit while `requested_seq > applied_seq` reconciliation re-pokes on broker recovery (see section 3).
- **State payloads or multi-type commands in `DiscardOld` coalesced streams** — never put *any* state payload (including full snapshots, mutable deltas, partial patches, or one-shot flags like `ForceSink: true`) or distinct command messages (e.g. `sink` or `repost` alongside updates) on a `DiscardOld` subject. Coalesced subjects are strictly stateless wakeup pokes over already-committed durable truth—never a write transport for a consumer—because overwriting an unconsumed message clobbers commands/deltas and invites out-of-order overwrite races. Persist monotonic sequence watermarks (`requested_seq > applied_seq`) in durable state instead.
- **Unbounded coalescing loops inside `restate.Run` or routing high-frequency UI ticks through Restate** — traps invocations past caller timeouts and bloats RocksDB journals. Persist view state in Postgres and synchronously publish a signal-only NATS poke; when a Restate workflow itself emits a notification, still journal that NATS publish inside `restate.Run` (never emit unjournaled side effects) so NATS serves as the durable protective layer against external APIs.
- **Invoking Restate ingress inside `/healthz` or readiness probes** — calling a Restate service/Virtual Object handler through `RESTATE_INGRESS_URL` inside `/healthz` queues journaled probes during restarts, drains, or replay and causes readiness timeouts even while the worker is alive. Check the local listener and whatever local dependencies are actually needed to serve traffic (e.g., short-timeout DB/broker connectivity); never gate readiness or liveness on Restate Admin API reachability (expose `RESTATE_ADMIN_URL` checks as a diagnostic or metric if wanted).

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

4. **A broker outage must not fail or hang accepted mutations.** Once an HTTP handler has already committed durable state to Postgres, it must NEVER return `503` just because a downstream JetStream publish failed during a broker outage. With Restate provisioned, commit state and hand (or fall back) the publish to a one-way Restate `ServiceSend` that awaits `PubAck` and retries until the broker recovers, so the committed HTTP request returns `2xx` promptly instead of waiting on or failing with the broker. For coalesced projections backed by Postgres, commit durable truth (`requested_seq`), attempt the signal-only poke with a short deadline, return `2xx` on commit (never `503` after commit), and rely on startup plus bounded periodic reconciliation of `requested_seq > applied_seq` to converge once the broker recovers. Reserve synchronous `PubAck`-or-`503` strictly for stateless HTTP-to-JetStream ingestion that commits no local Postgres state: publish directly awaiting `PubAck` with a short deadline and return a prompt retriable `503` when the broker is unavailable rather than hanging or silently dropping.

---

## 4. Error Classification & Retry Discipline

Classify every error explicitly at the boundary where it occurs:

- **Retriable (transient)**: Network blips, 502/503/504, 429 rate limits (honor `Retry-After` / reset headers), pool/context timeouts, Postgres connection/serialization/resource errors (`08`, `40`, `53`, `57`), **and rolling-migration schema races (`42703` `undefined_column`, `42P01` `undefined_table`)** so a service rolling out ahead of a migration retries across the window instead of sealing a permanent 500 under an `Idempotency-Key`.
- **Terminal (non-retriable)**: Validation/400, not found/404, stale-generation/conflict/412, deterministic Postgres errors (`22` data exception, `23` integrity/constraint, `0A`, `2B`, `2D`, `25`, and non-migration class `42` syntax/permission errors like `42601`/`42501`).
- **409 vs 412 in Restate**: Terminal `409` is reserved for Restate's own invocation cancellation. Never emit `409` for domain conflicts — use `412`. Killed `RunAsync` closures whose handler already moved past the await must also return terminal `412` (never a retriable error, which triggers replay storms).
- **No low finite retry caps or short retry windows**: Never cap transient `5xx`/`429`/`408`/network delivery retries with custom application-level low attempt caps (e.g., 3–5 attempts) OR custom short elapsed-time retry windows/deadlines (e.g., 25s–60s retry windows) and prematurely mark entities permanently `failed`, unless the specification explicitly defines a retry budget. This ban applies equally to `restate.Run` step retry options AND to self-scheduled delayed `ServiceSend`/`ObjectSend` retry chains (e.g., `429 Retry-After` or custom backoff loops): never cut off transient retries early via an invented attempt cap or elapsed-time cutoff. On Restate, rely on the cluster's default retry-then-pause policy (~1h exponential backoff, then pause preserving the journal) with zero per-step retry caps or custom elapsed-time cutoffs; cutting off retries early converts transient outages into permanent `TerminalError` failures. When no Restate runtime is provisioned, use high `MaxDeliver` + `NakWithDelay` rather than low finite retry limits or short elapsed-time cutoffs.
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

## 6. Rationalizations & Red Flags

| Rationalization | Reality |
| :--- | :--- |
| "Restate is overkill here; Postgres `FOR UPDATE SKIP LOCKED` + a short polling loop covers durability." | Hand-rolled DB pollers couple lease/lock duration to worker pools, block sibling work on slow callbacks, drop work on `advance-before-send` crashes, and invite hardcoded retry caps. When Restate is provisioned in the environment/stack and the workload needs stateful coordination, use Virtual Objects + delayed sends + stateless `Service` offload instead of a DB poller (for independent, stateless work items, use a durable JetStream pull consumer). |
| "Running the Restate worker inside the same process/deployment as the HTTP API server is simpler." | On deploys, `RestateDeployment` keeps old worker revisions alive to gracefully drain pinned in-flight invocations. Co-locating HTTP ingress with the Restate worker stalls stateless rollouts, serves mixed HTTP versions during drains, or kills draining work. Split them into separate processes/deployments communicating over Restate ingress. |
| "I'll add a quick `status='processing'` update in Postgres to track active work." | Crashes strand rows or drift from Restate's journal. Keep Postgres `PENDING`; let the Virtual Object own exclusivity. |
| "I'll cap retries at 3–5 attempts or a 25s–60s elapsed-time window so transient delivery failures don't loop forever." | Unless the specification explicitly defines a retry budget, custom low attempt caps AND short elapsed-time retry windows/deadlines convert transient `5xx`/`429`/`408`/network outages into permanent `failed` entities or `TerminalError`s—whether configured on `restate.Run` step retry options or enforced in self-scheduled delayed `ServiceSend`/`ObjectSend` retry chains (`429 Retry-After` or custom backoff loops). Rely on Restate's default retry-then-pause policy (or high `MaxDeliver` + `NakWithDelay` when no Restate runtime is provisioned). |
| "Push consumers are simpler for event listeners on JetStream." | Push prefetches up to 1,000 msgs whose `AckWait` expires while serial handlers run, causing redelivery storms. Use pull with `PullMaxMessages(1)`. |
| "The requirements don't mention Restate (or we're extending an existing Postgres + NATS service), so Postgres queues / JetStream consumers are what was asked for." | Silence is not an exclusion when an entity has durable lifecycle transitions (`pending -> completed | failed | cancelled`) with concurrent external operations (`Cancel`/updates racing async delivery, conflict arbitration, terminal-state stickiness, or durable retries) — build it on a keyed Restate Virtual Object + stateless `Service` offload when Restate is provisioned. Conversely, only classify work as independent, stateless work items (durable JetStream pull consumer) when each item is single-pass fire-and-complete with no concurrent external mutations. |
| "All SQLSTATE class `42` errors are permanent bugs." | `42703` and `42P01` happen during rolling upgrades ahead of migrations. Keep them retryable so `Idempotency-Key` doesn't seal a permanent 500. |
| "I'll use `restate.Sleep` inside this Virtual Object handler to back off." | Sleeping holds the exclusive lock and blocks `Cancel`, status queries, and amendments. Return and use `ObjectSend` + `WithDelay`. |
| "I'll call this external webhook inside the Virtual Object handler—`restate.Run` will retry it." | Slow or retrying outbound HTTP I/O holds the exclusive key lock and blocks `Cancel`, `Update`, and `Get` just like `restate.Sleep`. Offload outbound I/O to a stateless `Service` via `ServiceSend` with a monotonic generation/version fencing token and deterministic `Idempotency-Key`. |
| "Returning `restate.TerminalError` from an async `ServiceSend` handler is enough to fail the workflow." | `ServiceSend` is fire-and-forget from the caller's perspective, so a `TerminalError` inside the stateless `Service` is invisible to the Virtual Object and strands the entity in `running` forever. On terminal outbound failures (`400`/`404`/`412`), explicitly report the failure back to the owning Virtual Object via `ObjectSend` with the fencing token / `dispatch_id` and a deterministic `Idempotency-Key`. |
| "Unit tests with mocks are enough; always-replay tests are overkill." | Non-determinism (`map` iteration, `time.Now()`, unjournaled steps) only surfaces on replay. Always-replay catches `RT0016` before production. |
| "This NATS notification is best-effort, so I'll fire-and-forget in a goroutine." | NATS exists to shield callers from external APIs. 100% of JetStream publishes must synchronously await `PubAck` and return a retriable error on failure (for post-commit Restate mutations, hand the publish to a one-way `ServiceSend` that awaits `PubAck` and retries instead of blocking the HTTP response; for stateless HTTP ingestion, publish directly awaiting `PubAck` and return `503` if the broker is unavailable). |
| "I'll put the full snapshot, delta payload, or a boolean flag in a `MaxMsgsPerSubject: 1` stream so bursts collapse for free and the consumer can persist it." | Using a coalesced stream as a write transport destroys read-latest-DB-truth, clobbers earlier deltas/flags, and re-introduces out-of-order overwrite races. Use signal-only wakeup pokes over already-committed durable truth with monotonic sequence watermarks (`requested_seq > applied_seq`). |
| "I'll put a second command message type like `sink` or `repost` on the same `MaxMsgsPerSubject: 1` subject." | `DiscardOld` overwrites by subject regardless of message type—the very next update immediately clobbers the unconsumed `sink`/`repost` command. Persist the command/intent in durable state (advancing `requested_seq`) and publish only a stateless wakeup poke. |
| "I'll call a Restate Ping/Health handler through ingress inside `/healthz` to prove end-to-end readiness." | Calling a Restate service/Virtual Object handler through `RESTATE_INGRESS_URL` inside `/healthz` queues journaled probes during restarts, drains, or replay and causes readiness timeouts even while the worker is alive. Check the local listener and whatever local dependencies are actually needed to serve traffic (e.g., short-timeout DB/broker connectivity); never gate readiness or liveness on Restate Admin API reachability (expose `RESTATE_ADMIN_URL` checks as a diagnostic or metric if wanted). |

---

## 7. Pre-Finish Verification Checklist

Before declaring any resilient service design or implementation complete, verify every applicable item:

- [ ] Three-outcome failure table completed for every external call, DB mutation, and NATS publish.
- [ ] Component & deployment boundaries enforced: separate `cmd/` binaries/processes for stateless HTTP/API ingress and `*-restate` workers (unless an explicit packaging constraint forbids multiple binaries), talking only over Restate ingress for separate `Deployment` vs. `RestateDeployment` lifecycles, and `/healthz` never invokes Restate ingress.
- [ ] Single source of truth enforced: zero pre-ingress DB tracking writes, zero out-of-journal `PROCESSING` mutations.
- [ ] All Restate side effects, DB calls, NATS publishes, and clocks wrapped in named `restate.Run` steps using inner `rc` only; no goroutines, channels, `select`, unsorted map iteration, or unbounded coalescing loops in replayable code.
- [ ] Errors explicitly classified: `42703`/`42P01` retryable, conflicts use `412` (never `409`), zero unrequested low attempt caps or short elapsed-time retry windows/deadlines on transient `5xx`/`429`/`408`/network failures across both `restate.Run` step retry options and self-scheduled delayed `ServiceSend`/`ObjectSend` retry chains.
- [ ] Exclusive Virtual Object handlers never hold locks across sleeps, backoffs, or slow/retrying outbound HTTP I/O (offload outbound I/O to a stateless `Service` via `ServiceSend` with a fencing token and outbound `Idempotency-Key`; report terminal outbound failures `400`/`404`/`412` back to the owning Virtual Object via `ObjectSend` with the fencing token and deterministic `Idempotency-Key`; schedule 429 `Retry-After` via `ServiceSend` + `WithDelay` using a monotonic ordinal Restate key and unchanged outbound HTTP `Idempotency-Key`) and form zero synchronous call cycles.
- [ ] 100% of JetStream publishes synchronously await `PubAck` (zero fire-and-forget); coalesced streams (`MaxMsgsPerSubject: 1`, `DiscardOld`) carry signal-only pokes backed by durable state + monotonic sequence watermarks.
- [ ] Every JetStream consumer is a named durable pull consumer with `AckExplicit`, `InProgress` heartbeats, `PullMaxMessages(1)` for serial handlers (or a bounded multi-slot worker pool for concurrent dispatchers), and policy-matched recovery (`DeliverAll` for `WorkQueue`, `DeliverByStartSequence` for `Limits`).
- [ ] Runtime behavior checklist exercised against live processes (strictly against **confirmed disposable/ephemeral** Postgres, NATS, and stubbed receivers—never shared or production endpoints; `.env` presence alone does not confirm isolation; if isolation cannot be confirmed, skip the live tests and report why): SIGTERM drain within a few seconds, SIGKILL recovery within the stated SLA, terminal 4xx never retried, retriable errors retried across restarts, poison JetStream messages `Term`ed (`NumAckPending == 0`), no global lock or worker causing head-of-line blocking, coalesced projections converge to the final state, in-flight calls complete (not abort) on SIGTERM, mutations respond during a broker outage, and hung tenants do not delay a healthy one.
- [ ] Every stated requirement is mapped to a mechanism and a test; time budgets sum within the SLA; terminal states are sticky against late events; conflicting concurrent requests have a deterministic winner; full smoke test re-run after the final edit (checklist section 8).
- [ ] Fault-injection tests cover duplicate delivery, mid-step crash/replay, and race detection (`go test -race`); Restate handler changes pass an **always-replay** test (`RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m`).
- [ ] Cross-boundary integration check passes (when isolation is confirmed): run an end-to-end integration test across real component and protocol boundaries (HTTP front door -> Restate ingress -> Restate worker / JetStream bridge, exercising create/submit -> async event/delivery -> cancel/query) rather than stopping at unit tests that mock each component's outbound client in isolation. Run this strictly against **confirmed disposable/ephemeral backing services** (such as a disposable `restate-server` child process via `services/eri/pkg/restatetest` under the `restateintegration` build tag with a `restate-server` binary, in-process embedded NATS, ephemeral Postgres, or a workspace-provided disposable test stack—`.env` presence alone does not confirm isolation), **never** against shared or production cluster endpoints. Stub or disable every real outbound integration before running, and stop temporary processes and deregister test deployments afterward; if isolation cannot be confirmed or no disposable stack is available, skip the live check and report why.
