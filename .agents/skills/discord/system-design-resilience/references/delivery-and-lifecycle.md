# Webhook Delivery, Graceful Shutdown & Crash-Recovery Runbook

Applies to any service (Restate-based or plain Postgres + JetStream) that delivers outbound webhooks, consumes events, or runs multiple replicas. Black-box chaos tests (SIGTERM, SIGKILL, restart, poison messages, slow receivers) check these behaviors; verify each one against a real process, not only unit tests.

## 1. Graceful SIGTERM drain (rolling deploys)

A replica that ignores or mishandles SIGTERM is the most common cause of "drain timed out" failures. Required shutdown order, with a hard overall cap well under the orchestrator grace period (target < 5s total):

1. On SIGTERM, flip readiness (`/healthz` -> 503) and stop *accepting* new work: stop fetching from JetStream (stop/drain the consume context), stop claiming outbox rows, stop timers.
2. `http.Server.Shutdown(ctx)` with a short bounded context (2-3s). Never call it with an unbounded context; fall back to `Close()` when the deadline passes.
3. Cancel the root context so in-flight DB calls, webhook POSTs, and `Fetch`/`Next` calls abort. Every long-running loop must select on `ctx.Done()`; every outbound call must use a request context derived from the root context (never `context.Background()`).
4. Wait for worker goroutines with a `sync.WaitGroup` bounded by a timeout, then `nc.Drain()`/`Close()` and `pool.Close()`. `pool.Close()` blocks until connections are returned, so cancel contexts first.
5. Exit 0. In-flight work that was cut off must be safe to redo (leases expire, messages are un-acked and redelivered).

Pitfalls: a blocking `Fetch` with a long `MaxWait` that ignores ctx; a worker sleeping with `time.Sleep` instead of `select` on timer/ctx; holding a DB transaction open while posting a webhook; `signal.NotifyContext` created but never wired to the server and workers; the consumer being already bound to another replica (see 4).

## 2. Delivery retry timing must be SLA-aware

Tests restart or kill the process between attempts and expect the retry to land within seconds.

- Persist retry state (`attempt`, `next_attempt_at`) in the durable store with the outbox row; never keep retry timers only in memory.
- Use short initial backoff (e.g. 200ms-1s, doubling, capped at ~5-10s, with jitter) for transient failures. Do not use 30s+ initial delays or a poll interval above ~250ms; a wake-on-commit notifier plus a short poll fallback is the pattern.
- After a crash, rows that were claimed but not completed must be reclaimable almost immediately: use short lease durations (e.g. 5-10s, or less than the stated recovery SLA) and reclaim expired leases in the same query that claims new work. If the spec states a recovery SLA (e.g. 15s), lease expiry + poll interval + backoff must fit inside it with margin.
- A retry that was scheduled before a restart must still fire after the restart at roughly its original time, not reset to a long delay.
- `429` with `Retry-After`: honor it (delta-seconds or HTTP-date), but cap it to something sane and do not count it against terminal-failure attempts. A hung receiver needs a per-request timeout (e.g. 2-5s) so one slow endpoint cannot stall the worker; process different endpoints/releases concurrently.

## 3. Error classification for outbound HTTP (explicit matrix)

- 2xx: success, mark delivered.
- 5xx (500/502/503/504), 408, 425, network error, timeout/hang: retriable; keep retrying with backoff. Do not give up after a small fixed attempt count unless the spec states one.
- 429: retriable, honor `Retry-After`.
- Other 4xx (400, 401, 403, 404, 410, 422...): **terminal**. Make exactly one attempt, mark the outbox row dead/done in the same transaction as the consequent state change (e.g. fail the step if that dispatch is still current), and never re-enqueue it. A terminal 400 that gets retried repeatedly is a bug in the classifier or in the row-completion path; check that the "give up" branch actually updates the row so the worker does not re-claim it.
- Test every class with a table-driven test that counts attempts per class at the receiver.

## 4. JetStream consumer settlement under chaos

- Every message must reach a final settlement: `Ack` (applied or duplicate), `Term` (poison: malformed JSON, unknown event type, schema-invalid, permanently inapplicable), or `NakWithDelay` (transient: DB down, timeout). Never leave a message unsettled; `NumAckPending` must return to 0 after poison pills are processed.
- Call `Term` (or `Ack`) synchronously on the poison path **before** returning from the handler; do not `return` early on a decode error without settling. Check the error from `Ack`/`Term` and log it.
- Transient DB outage: `NakWithDelay(1-2s)` rather than plain `Nak` (hot loop) or leaving it to `AckWait` (slow). Make `AckWait` modest (e.g. 15-30s) and set `MaxDeliver` high or unlimited for transient errors; only poison messages are terminated.
- A durable consumer is shared by replicas: every replica must bind to the same named durable with `CreateOrUpdateConsumer`/`Consumer` lookups, not create a new one, and must not fail when the consumer already exists or "is already bound to a subscription". With pull consumers, multiple replicas calling `Fetch`/`Consume` on one durable is the supported pattern; avoid push `Subscribe` with a queue-bound durable that rejects a second binding.
- Dedupe on `event_id` in the same DB transaction as the state change, so redelivery after crash-before-ack is harmless.
- Messages for entities that do not exist yet or are not applicable yet should be handled deliberately (NakWithDelay for a bounded time if creation may race, otherwise Term), never silently dropped or looped forever.

## 5. Multi-replica serialization without head-of-line blocking

A single global lock (global advisory lock, one process-wide mutex) serializes everything and makes one slow or large release delay every other release. Prefer:

- Per-entity row lock (`SELECT ... FOR UPDATE` on the release row) for per-entity transitions.
- A narrow, short-lived lock keyed per shared resource (e.g. `pg_advisory_xact_lock(hashtext('repo:'||repo))`) plus a partial unique index as the database-level backstop for cross-entity exclusivity. Take multiple such locks in a deterministic sorted order; commit the first entity before dispatching waiters in a separate transaction to avoid lock-order deadlocks.
- Never do network I/O, full-table scans of all active entities, or O(all releases) reconciliation inside the locked section. Reconcile only the entities affected by the freed resource.
- Scale test: with 30+ concurrent entities in flight, a fresh entity's create-to-dispatch latency should stay in the low hundreds of milliseconds. Measure it.

Also keep timeout enforcement entity-scoped: persist `deadline_at` per step with an index, sweep with a short interval using `WHERE deadline_at <= now() ... FOR UPDATE SKIP LOCKED LIMIT n`, and re-check status/dispatch_id under the entity lock so exactly one terminal outcome wins. After a SIGKILL, overdue deadlines must fire immediately on restart.

## 6. Coalesced status/notification storms

When a state change burst produces many snapshot notifications, deliver in order per entity but collapse: keep a per-entity `requested_seq` / `applied_seq` watermark, send the latest snapshot only, and always send the final snapshot (including terminal/archived state) last. A slow or failing status receiver must not delay step dispatch, API latency, or other entities: deliver status cards from a separate worker/queue from dispatches. Test that the final archived card is eventually delivered even after the receiver returns errors during the storm.

## 7. Verify with a real process

Before finishing, build the real binary and exercise: start two replicas against the same Postgres/NATS, send SIGTERM to one mid-traffic (it must exit within seconds and the other keeps serving), SIGKILL one mid-delivery (work resumes on the survivor/restart within the SLA), publish poison messages (check `NumAckPending == 0`), and run the 503/429/400/hang matrix counting receiver attempts. Fix any step that times out by finding which loop ignores ctx or which backoff/lease is too long.
