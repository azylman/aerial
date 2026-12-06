# Runtime Behavior Checklist (Process Lifecycle, Recovery SLAs, Isolation)

> **Isolation requirement (mandatory before any live test):** Run destructive checks (SIGTERM, SIGKILL, poison payloads, DB outages, multi-replica contention) **strictly against confirmed disposable or ephemeral Postgres, NATS, and receivers, with all real outbound integrations stubbed or disabled**. Never run these tests against shared or production endpoints (`.env` presence alone does not confirm isolation). If isolation cannot be confirmed, skip the live tests and report why.

Designs that read well on paper still fail live chaos checks: rolling restarts, SIGKILL, poison messages, flapping receivers, and many tenants sharing one process. Verify each item below against a **running process**, not just by reading code. When **no Restate runtime is provisioned**, if a heavier architecture cannot be made to satisfy these quickly and verifiably, pick the simpler one you can actually test. **For stateful coordination workloads (per-entity state, multi-step dependencies, cross-replica exclusivity, or durable timers) wherever a Restate runtime is provisioned in the environment or stack (including Aerial), Virtual Objects and delayed sends remain required**—report an inability to exercise Restate locally rather than switching to DB claim queues, advisory locks, or polling tickers. Independent, stateless work items may use a durable JetStream pull consumer with bounded, isolated dispatch even when Restate is provisioned.

## 1. Graceful SIGTERM drain (rolling deploys, multi-replica)

- Trap `SIGTERM`/`SIGINT` with `signal.NotifyContext`; on signal, in this order: flip readiness to not-ready, stop pulling new messages / stop claiming work, stop accepting new HTTP connections (`http.Server.Shutdown` with a bounded context), let in-flight handlers and outbound calls **finish** (cancel only those still running at the drain deadline), then close pools and the NATS connection.
- Use two contexts. The **intake context** is cancelled by the signal and stops pulls, claims, and timers. The **work context** for requests already being processed is derived with `context.WithoutCancel` and cancelled only when the drain deadline expires. Passing the signal context into an outbound request aborts it the instant SIGTERM arrives, which is a cancellation, not a drain. The drain deadline must exceed the normal in-flight call duration, and results must still be recorded before pools close.
- Test: hold a receiver response for a few seconds, send SIGTERM mid-request, and assert the receiver sees the request complete and the success is persisted.
- Total drain budget must be short (a few seconds). Every long-lived loop (consumer, dispatcher, sweeper, timers) must select on the shutdown context; no loop may block on an un-cancellable call (`time.Sleep`, DB query without context, `Fetch` without `MaxWait`, HTTP request without context and timeout).
- Use `Fetch(..., MaxWait(short))` or a cancellable `Messages()` iterator and call `Stop()`/`Drain()` on shutdown; never wait for a pull that can only return when a message arrives.
- Un-acked messages still in flight at the drain deadline must be released (Nak or let AckWait expire quickly) so the sibling replica takes over immediately.
- Test: start 2 replicas, send SIGTERM to one while traffic flows, assert it exits within the budget and the other keeps serving with no lost or stuck work.

## 2. Crash recovery within a tight SLA (SIGKILL)

- When no Restate runtime is provisioned (or for independent stateless consumers using JetStream rather than Restate), any "claimed" or "leased" work must have a short lease (seconds, not minutes) and a recovery path that runs at startup **and** periodically on every replica; do not rely on a single long ticker or on a minutes-long AckWait/lease. Do not size a lease to cover the longest possible request; keep it short and **renew it by heartbeat** while the owner is alive, so a dead owner's work is reclaimed within seconds. (For stateful coordination workloads when Restate is provisioned, rely on Virtual Object durability and delayed self-sends rather than DB leases or periodic sweep loops.)
- On startup, before declaring ready, re-scan durable state for: dispatches not yet delivered, steps with deadlines already passed, and rows whose lease is stale. Resume them immediately.
- Persist deadlines and next-attempt times as absolute timestamps in durable storage; never rely on in-memory timers alone. Timer wake-ups are only a latency optimization over a durable scan.
- Set JetStream `AckWait` short (e.g. 5-10s) with `InProgress` heartbeats for slow handlers so a killed consumer's messages are redelivered fast.
- Test: SIGKILL mid-delivery and mid-transition; assert every pending effect is delivered after restart within the SLA, and none is delivered twice with different idempotency keys.
- **Restate workers must come back where Restate expects them**: pinned invocations are retried against the deployment URI they started on. A restarted worker of the same revision must serve that same URI (configured address and port, never ephemeral), and replicas of one revision should share it so a surviving replica can take over. Changed handler code gets its own revision URI; never point an old revision's URI at it. Startup registration must succeed when the deployment is already registered, or the restarted worker never becomes ready.
- Test with Restate: SIGKILL the worker while an invocation is mid-call, including the replica that performed registration, and assert the entity reaches its terminal state within the SLA. Retry backoff accumulated while the endpoint was down counts against that SLA; inspect the invocation's last failure if it stays pending.

## 3. Error classification matrix for outbound delivery

Write and test a table before coding the sender:

- 2xx: success, mark delivered.
- 408, 425, 429, 5xx, connection refused/reset, DNS error, timeout/hang: **retriable**. Backoff with jitter, bounded per-attempt timeout (a hanging receiver must not stall other deliveries), retries survive process restart because attempt count and `next_attempt_at` live in durable storage. 429 honors `Retry-After`.
- Other 4xx (400, 404, 410, 412, 422): **terminal**. Exactly one attempt; do not retry. Record the failure and apply the domain consequence (e.g. fail the owning step) in the same transaction.
- Keep the same idempotency key across all retries of one logical dispatch.
- Never use a global attempt cap that converts a long transient outage into a permanent failure unless the spec states one; never apply retry to terminal codes. A handful of attempts with sub-second backoff is such a cap: it is exhausted within seconds while the receiver is still returning 503/429. If retries must be bounded, bound them by elapsed time (hours), and never shorten a `Retry-After` wait.
- Test a receiver that fails with 503 and 429 more times in a row than any small retry count (e.g. 8) and then succeeds: the entity must end successful, not failed.
- Test every row of the matrix, including: terminal code produces exactly 1 request, retriable code keeps retrying across a restart, a hung receiver does not delay deliveries to healthy receivers.

## 4. JetStream settlement discipline

When requirements define a stream as the service's event bus and ask the worker to react to those events, **consume the stream** with a shared named durable pull consumer. Publishing to it while driving reactions only from database rows leaves the stream with no consumer: events from other producers are ignored and poison handling cannot be exercised. Producers publish directly to the stream awaiting `PubAck`; the consumer idempotently processes or records the resulting work, then `Ack`s, and slow outbound I/O runs with bounded concurrency.

Every message must reach exactly one settlement, on every path including panics and shutdown:

- Success or already-applied duplicate: `Ack`.
- Poison/undecodable/permanently invalid (bad JSON, unknown release, schema violation, deterministic domain rejection): `Term` immediately — never `Nak`, never leave pending. After a burst of poison messages, `NumAckPending` must return to 0.
- Transient failure (DB outage, timeout, lock timeout): `NakWithDelay` (short, jittered). Do not Term on transient errors and do not block the consumer in an in-process retry loop.
- Events for entities that do not exist **yet** may be a race with creation: decide explicitly (short delayed Nak with a bounded redelivery count, then Term) rather than defaulting.
- Set `MaxDeliver` high enough that transient outages do not drop events, and still `Term` deterministic failures on first sight.
- Test: publish poison payloads interleaved with valid events; assert valid events still apply, poison is dropped, and `NumAckPending == 0` and `NumPending == 0` afterward. Then take the DB down briefly and assert events are applied after recovery.

## 5. Isolation at scale (no head-of-line blocking)

- Do not serialize unrelated entities behind one global lock, one global worker goroutine, or one global queue. Serialize per key using a **Virtual Object key** (required for per-key stateful coordination whenever a Restate runtime is provisioned), or—when no Restate runtime is provisioned—a row lock on the entity or per-key advisory lock; keep any cross-entity invariant (e.g. per-repo exclusivity) enforceable with a narrow lock or a unique index scoped to that resource.
- Outbound I/O never runs while a DB transaction or key lock is held.
- Dispatch workers (**when no Restate runtime is provisioned**; for stateful coordination with Restate provisioned, offload outbound I/O to a stateless `Service` via `ServiceSend` instead of DB claim loops, while independent stateless work items may use a durable JetStream pull consumer with bounded, isolated dispatch): claim batches with `FOR UPDATE SKIP LOCKED` and deliver concurrently with a bounded worker pool; a slow or failing receiver must only delay its own rows (per-row `next_attempt_at`, not a shared sleep).
- A bounded pool alone does not isolate: a few hung receivers fill every slot. In DB or broker dispatchers, enforce a **small in-flight cap per tenant and per destination** (e.g. 2-4) when claiming, keep the global pool far larger than that cap times the number of slow tenants you expect, and claim only what can start immediately.
- Size from the worst case: slow destinations x per-destination cap, summed over every delivery kind sharing the pool, must stay well below total slots. A healthy request must never wait for a slow one to time out. A serial consumer must only hand work off, never perform the slow call itself.
- Treat the latency target as a hard bound with margin: add up poll interval, queue handoffs, and consumer pickup, and measure under the slow load. Narrowly missing it is still a failure.
- Never wait for a whole claimed batch to finish before claiming again; refill each slot as it frees. Keep the idle poll interval well under the latency target.
- Apply the same rule to every stage (consumer fan-out, relay, dispatcher), not only the final HTTP call.
- Preserve per-entity ordering only where required (e.g. status snapshots per release), by keying ordering on that entity rather than globally.
- Fan-out sweeps must be indexed and bounded (only rows that are due), not full-table scans of all entities on every mutation.
- Test: with ~30 concurrent entities, a few of them having slow/failing receivers, an unrelated "canary" entity must still complete within about a second or two. Include several tenants whose receivers hang until timeout, each with many queued items, and enqueue the canary **after** the backlog.

## 6. Coalesced / latest-wins projections must converge

- The final state must always be delivered even when intermediate updates are coalesced or dropped: after the burst ends, a delivery of the **latest** snapshot (highest sequence, terminal flags like `archived`) must occur. Track `requested_seq` vs `applied_seq` in durable state and keep re-delivering until they match.
- Delivery is monotonic per entity: never send a lower sequence after a higher one was acknowledged by the receiver.
- A failing status receiver must not block control-plane mutations (state transitions commit first; projections follow asynchronously).
- Test: fire a storm of rapid transitions, then assert the last observed card has the final sequence and terminal fields, within a few seconds of the last mutation.

## 7. Verify what you built

- Broker outage: stop the disposable broker and test according to architecture. For stateless HTTP-to-JetStream ingestion (no local state committed), calling the ingest endpoint must return a prompt retriable error (`503`) rather than hanging or silently dropping. For Restate-backed workflows, accepted mutations must respond promptly with their normal success status while one-way `ServiceSend` retries publishing until the broker recovers; restore the broker and assert every accepted event is published. For Postgres-backed coalesced projections, accepted mutations must respond promptly after commit and converge to `applied_seq == requested_seq` once the broker recovers via startup/periodic reconciliation (without requiring a new mutation or process restart).
- Run the service as separate OS processes (two replicas on different ports against the same **disposable/ephemeral** Postgres and NATS, with real outbound integrations stubbed) in your own smoke test, and exercise SIGTERM, SIGKILL, poison messages and a hung webhook receiver at least once before finishing. Unit tests of pure functions do not catch lifecycle bugs. If disposable backing services cannot be confirmed, skip the live smoke test and report why.
- Check `/healthz` flips to 200 only after every component that serves traffic is actually running, and that a second replica starting against the same durable consumer name does not fail with "already bound" — use a shared named durable pull consumer (create-or-update, not create-exclusive) so replicas compete safely. `/healthz` must check the local listener and whatever local dependencies are actually needed to serve traffic (e.g., short-timeout DB/broker connectivity), must never gate readiness or liveness on Restate Admin API reachability (expose `RESTATE_ADMIN_URL` checks as a diagnostic or metric if wanted), and must never invoke a Restate handler through `RESTATE_INGRESS_URL`.
- When no Restate runtime is provisioned, if a dependency cannot be exercised end-to-end in your environment, do not make it load-bearing; prefer the design whose crash, drain, and retry behavior you have demonstrated. For stateful coordination workloads wherever a Restate runtime is provisioned in the environment or stack (including Aerial), keep Restate and report if a disposable Restate environment is unavailable rather than switching architectures; independent stateless work items may use a durable JetStream pull consumer with bounded, isolated dispatch.

## 8. Requirement traceability and edge semantics

- Before coding, list every numeric and behavioral requirement in the task (time limits, retry rules, ordering, "exactly once", terminal states) and map each to one mechanism and one test. A requirement with no test is assumed broken.
- Time budgets compound: if the spec says "recovered within N seconds", sum lease/AckWait + scan interval + backoff + startup time; the sum must fit N with margin. Shorten the largest term, not the smallest.
- Terminal states are sticky: once an entity is failed/archived/completed, late events, retries, and duplicate deliveries must not move it back. Enforce with a guarded `UPDATE ... WHERE state = <expected>` and test the late-arrival case.
- Concurrent conflicting requests with the same idempotency key or same entity (create vs. create, cancel vs. complete) must produce one deterministic winner and a defined response for the loser (e.g. `412` for Restate domain conflicts—never `409`, which is reserved for Restate invocation cancellation; `409` is only for non-Restate public HTTP APIs—vs. replay of the stored result), never a 500 or duplicate effect.
- Startup must retry dependencies (DB, broker) with backoff instead of exiting or reporting ready early.
- After your final code edit, re-run the full smoke test; late refactors are the most common source of regressions.

## 9. Closing the last gaps (common residual failures)

- **Spec-literal numbers and names**: copy endpoints, header names, status codes, field names, env/flag names, and limits verbatim from the task. Grep your code for each one before finishing; a near-miss (wrong path, 200 vs 201/202, wrong JSON key) fails silently.
- **Every blocking call gets a timeout**: HTTP clients, DB queries, broker fetches, and lock acquisition. A hung dependency must degrade one request or row, never the whole process or shutdown.
- **Shutdown order**: stop accepting new work (fail readiness, close listeners) -> let in-flight handlers and deliveries finish under a bounded deadline -> flush/settle in-flight messages -> close broker and DB. Messages still in flight at the deadline are released for redelivery (Nak) rather than dropped.
- **Duplicate-safe writes**: turn unique-violation and serialization-failure errors into the defined idempotent outcome (replay stored result or deterministic conflict code) and retry serialization failures a bounded number of times.
- **Idempotent consumers**: apply events with a guard on stored sequence/version so redelivery and out-of-order arrival are no-ops, and test by replaying the same stream twice.
- **Smoke-test the failure you fear most first**: if one requirement feels hardest (crash SLA, exactly-once, convergence), script that test before the happy path and keep it in the final run.
