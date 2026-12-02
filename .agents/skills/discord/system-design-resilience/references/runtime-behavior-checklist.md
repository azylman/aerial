# Runtime Behavior Checklist (Process Lifecycle, Recovery SLAs, Isolation)

> **Isolation requirement (mandatory before any live test):** Run destructive checks (SIGTERM, SIGKILL, poison payloads, DB outages, multi-replica contention) **strictly against confirmed disposable or ephemeral Postgres, NATS, and receivers, with all real outbound integrations stubbed or disabled**. Never run these tests against shared or production endpoints (`.env` presence alone does not confirm isolation). If isolation cannot be confirmed, skip the live tests and report why.

Designs that read well on paper still fail live chaos checks: rolling restarts, SIGKILL, poison messages, flapping receivers, and many tenants sharing one process. Verify each item below against a **running process**, not just by reading code. In projects that do **not** mandate Restate, if a heavier architecture cannot be made to satisfy these quickly and verifiably, pick the simpler one you can actually test. **In Aerial (or wherever Restate is the mandated platform), Virtual Objects and delayed sends remain required**—report an inability to exercise Restate locally rather than switching to DB claim queues, advisory locks, or polling tickers.

## 1. Graceful SIGTERM drain (rolling deploys, multi-replica)

- Trap `SIGTERM`/`SIGINT` with `signal.NotifyContext`; on signal, in this order: flip readiness to not-ready, stop pulling new messages / stop claiming work, stop accepting new HTTP connections (`http.Server.Shutdown` with a bounded context), let in-flight handlers and in-flight outbound calls finish or be cancelled, then close pools and the NATS connection.
- Total drain budget must be short (a few seconds). Every long-lived loop (consumer, outbox worker, sweeper, timers) must select on the shutdown context; no loop may block on an un-cancellable call (`time.Sleep`, DB query without context, `Fetch` without `MaxWait`, HTTP request without context and timeout).
- Use `Fetch(..., MaxWait(short))` or a cancellable `Messages()` iterator and call `Stop()`/`Drain()` on shutdown; never wait for a pull that can only return when a message arrives.
- Un-acked in-flight messages must be released (Nak or let AckWait expire quickly) so the sibling replica takes over immediately.
- Test: start 2 replicas, send SIGTERM to one while traffic flows, assert it exits within the budget and the other keeps serving with no lost or stuck work.

## 2. Crash recovery within a tight SLA (SIGKILL)

- In non-Restate architectures, any "claimed" or "leased" work must have a short lease (seconds, not minutes) and a recovery path that runs at startup **and** periodically on every replica; do not rely on a single long ticker or on a minutes-long AckWait/lease. (In Aerial/Restate services, rely on Virtual Object durability and delayed self-sends rather than DB leases or periodic sweep loops.)
- On startup, before declaring ready, re-scan durable state for: dispatches/outbox rows not yet delivered, steps with deadlines already passed, and rows whose lease is stale. Resume them immediately.
- Persist deadlines and next-attempt times as absolute timestamps in durable storage; never rely on in-memory timers alone. Timer wake-ups are only a latency optimization over a durable scan.
- Set JetStream `AckWait` short (e.g. 5-10s) with `InProgress` heartbeats for slow handlers so a killed consumer's messages are redelivered fast.
- Test: SIGKILL mid-delivery and mid-transition; assert every pending effect is delivered after restart within the SLA, and none is delivered twice with different idempotency keys.

## 3. Error classification matrix for outbound delivery

Write and test a table before coding the sender:

- 2xx: success, mark delivered.
- 408, 425, 429, 5xx, connection refused/reset, DNS error, timeout/hang: **retriable**. Backoff with jitter, bounded per-attempt timeout (a hanging receiver must not stall other deliveries), retries survive process restart because attempt count and `next_attempt_at` live in durable storage. 429 honors `Retry-After`.
- Other 4xx (400, 404, 410, 412, 422): **terminal**. Exactly one attempt; do not retry. Record the failure and apply the domain consequence (e.g. fail the owning step) in the same transaction.
- Keep the same idempotency key across all retries of one logical dispatch.
- Never use a global attempt cap that converts a long transient outage into a permanent failure unless the spec states one; never apply retry to terminal codes.
- Test every row of the matrix, including: terminal code produces exactly 1 request, retriable code keeps retrying across a restart, a hung receiver does not delay deliveries to healthy receivers.

## 4. JetStream settlement discipline

Every message must reach exactly one settlement, on every path including panics and shutdown:

- Success or already-applied duplicate: `Ack`.
- Poison/undecodable/permanently invalid (bad JSON, unknown release, schema violation, deterministic domain rejection): `Term` immediately — never `Nak`, never leave pending. After a burst of poison messages, `NumAckPending` must return to 0.
- Transient failure (DB outage, timeout, lock timeout): `NakWithDelay` (short, jittered). Do not Term on transient errors and do not block the consumer in an in-process retry loop.
- Events for entities that do not exist **yet** may be a race with creation: decide explicitly (short delayed Nak with a bounded redelivery count, then Term) rather than defaulting.
- Set `MaxDeliver` high enough that transient outages do not drop events, and still `Term` deterministic failures on first sight.
- Test: publish poison payloads interleaved with valid events; assert valid events still apply, poison is dropped, and `NumAckPending == 0` and `NumPending == 0` afterward. Then take the DB down briefly and assert events are applied after recovery.

## 5. Isolation at scale (no head-of-line blocking)

- Do not serialize unrelated entities behind one global lock, one global worker goroutine, or one global queue. Serialize per key using a **Virtual Object key** (required in Aerial and Restate-mandated platforms), or—in non-Restate projects only—a row lock on the entity or per-key advisory lock; keep any cross-entity invariant (e.g. per-repo exclusivity) enforceable with a narrow lock or a unique index scoped to that resource.
- Outbound I/O never runs while a DB transaction or key lock is held.
- Outbox/dispatch workers (**non-Restate projects only**; in Aerial/Restate, offload outbound I/O to a stateless `Service` via `ServiceSend` instead of DB claim loops): claim batches with `FOR UPDATE SKIP LOCKED` and deliver concurrently with a bounded worker pool; a slow or failing receiver must only delay its own rows (per-row `next_attempt_at`, not a shared sleep).
- Preserve per-entity ordering only where required (e.g. status snapshots per release), by keying ordering on that entity rather than globally.
- Fan-out sweeps must be indexed and bounded (only rows that are due), not full-table scans of all entities on every mutation.
- Test: with ~30 concurrent entities, a few of them having slow/failing receivers, an unrelated "canary" entity must still complete within about a second or two.

## 6. Coalesced / latest-wins projections must converge

- The final state must always be delivered even when intermediate updates are coalesced or dropped: after the burst ends, a delivery of the **latest** snapshot (highest sequence, terminal flags like `archived`) must occur. Track `requested_seq` vs `applied_seq` in durable state and keep re-delivering until they match.
- Delivery is monotonic per entity: never send a lower sequence after a higher one was acknowledged by the receiver.
- A failing status receiver must not block control-plane mutations (state transitions commit first; projections follow asynchronously).
- Test: fire a storm of rapid transitions, then assert the last observed card has the final sequence and terminal fields, within a few seconds of the last mutation.

## 7. Verify what you built

- Run the service as separate OS processes (two replicas on different ports against the same **disposable/ephemeral** Postgres and NATS, with real outbound integrations stubbed) in your own smoke test, and exercise SIGTERM, SIGKILL, poison messages and a hung webhook receiver at least once before finishing. Unit tests of pure functions do not catch lifecycle bugs. If disposable backing services cannot be confirmed, skip the live smoke test and report why.
- Check `/healthz` flips to 200 only after every component that serves traffic is actually running, and that a second replica starting against the same durable consumer name does not fail with "already bound" — use a shared named durable pull consumer (create-or-update, not create-exclusive) so replicas compete safely.
- In non-Restate projects, if a dependency cannot be exercised end-to-end in your environment, do not make it load-bearing; prefer the design whose crash, drain, and retry behavior you have demonstrated. In Aerial or any Restate-mandated platform, keep Restate and report if a disposable Restate environment is unavailable rather than switching architectures.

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
