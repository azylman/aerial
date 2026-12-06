# NATS & JetStream Engineering Reference

Authoritative patterns for designing durable event streams, work queues, and pull consumers on NATS JetStream (`github.com/nats-io/nats.go` + `jetstream`), alongside Core NATS for ephemeral traffic.

## 1. Core NATS vs. JetStream Boundary

- **Use JetStream** for any event, job, webhook, or state notification that must survive pod restarts, rolling deployments, or temporary downstream outages.
- **Use Core NATS** strictly for ephemeral, high-frequency, best-effort data (e.g., live audio frames, typing indicators) where a 5-second-old message is worthless after a crash.

## 2. Stream Design & Retention Policies

- **Hierarchical subjects**: `{domain}.{entity}.{event}` (e.g. `aerial.pr.opened`). Prefer one stream per retention/durability boundary over one stream per subject.
- **Storage**: Always `FileStorage` for durable streams; reserve `MemoryStorage` for ephemeral caches.
- **Retention**:
  - **`LimitsPolicy`**: Multi-consumer pub/sub fan-out streams (multiple independent services each maintain their own durable consumer cursor). Always bound `MaxAge` and `MaxBytes`.
  - **`WorkQueuePolicy`**: Competing-consumer job queues where each message is processed once and deleted upon `Ack`.
- **Publish-side deduplication (`DuplicateWindow` + `Nats-Msg-Id`)**:
  - Always attach a deterministic `Nats-Msg-Id` derived from the logical event identity (strip publish wall-clock timestamps).
  - In multi-agent or multi-tenant deployments, scope `Nats-Msg-Id` by agent/tenant so one tenant's message does not suppress another's.
  - Size `DuplicateWindow` longer than your slowest producer retry path (the 2-minute default is too short for slow retry loops).
- **Mandatory `PubAck` Invariant (Zero Fire-and-Forget)**:
  - **100% of JetStream publishes MUST synchronously await `PubAck` regardless of scenario** — never fire-and-forget in a detached goroutine or ignore publish errors.
  - NATS is the durable protective layer shielding callers and workflows from slow or rate-limited external APIs. If the JetStream publish itself fails, surface a retriable error (`503` on stateless HTTP ingress where no local state was committed, or a retriable `restate.Run` error / one-way `ServiceSend` when inside a Restate workflow) so the caller or workflow retries instead of silently dropping notifications. For post-commit coalesced projections where Postgres already recorded `requested_seq > applied_seq`, return success after the commit (never `503` after commit) and converge via startup plus bounded periodic reconciliation of `requested_seq > applied_seq`.
- **Coalesced Signal-Only Streams (`MaxMsgsPerSubject: 1` + `DiscardOld`)**:
  - Use for high-frequency state projections and rate-limited external API syncs (e.g. live status cards or widgets) where only the latest state matters and callers must never block on external API rate limits.
  - **Signal-only payloads**: Never put *any* state payload (full snapshots, mutable deltas, partial patches, or one-shot boolean flags like `ForceSink: true`) or multi-type command messages (e.g. `sink` or `repost` commands alongside updates) into a `DiscardOld` subject. A coalesced wakeup stream is strictly a stateless poke over already-committed durable truth—never a write transport for a consumer—because overwriting an unconsumed message clobbers earlier deltas/commands and re-introduces out-of-order overwrite races.
  - **Durable truth + monotonic watermarks**: Producers commit the latest state to PostgreSQL (advancing a monotonic state version / `requested_seq` watermark on every state change that should trigger a poke, including one-shot side effects), then synchronously await `PubAck` on the entity's coalesced subject. A single paced pull consumer wakes on the poke, reads current truth from the owning service/DB and captures `observed_seq` (the `requested_seq` read before the external call), applies the rate-limited external API edit, and on success advances `applied_seq` only to that captured value without moving it backwards (e.g. `applied_seq = GREATEST(applied_seq, observed_seq)` via the owning service) so concurrent requests committed mid-call remain pending for the next poke. On failure, leave `applied_seq` unchanged and settle with `NakWithDelay()`.
  - **Poke `Nats-Msg-Id` scoping**: Include the committed state version / `requested_seq` in each poke's `Nats-Msg-Id` (e.g. `(agent, entity, requested_seq)`), or omit `Nats-Msg-Id` on signal-only pokes. Never derive a poke's `Nats-Msg-Id` solely from the entity or subject — JetStream's deduplication window (default 2 minutes) would silently drop subsequent pokes for newer state changes while still returning a successful `PubAck`, leaving the downstream projection stale.

## 3. Pull-Only Consumer Invariant

Every durable JetStream consumer MUST be a **named durable pull consumer** (`DeliverSubject == ""`) with **`AckExplicitPolicy`** and **`PullMaxMessages(1)`** when handlers execute serially.

- **Why never push consumers or prefetch > 1 for serial handlers**: Push consumers (and multi-message pull prefetches) buffer messages client-side while their `AckWait` clock (default 30s) is already ticking. When a handler takes longer than a few seconds, queued messages expire `AckWait` before they even start, get redelivered to another pod, and replay *after* they already succeeded.
- **Why named durables**: Reject empty/ephemeral durable names for JetStream subjects. Overlapping pods during rolling updates share the named durable; **never delete the durable consumer on `Unsubscribe`**.
- **Short pull heartbeat**: Set `PullHeartbeat(5 * time.Second)` (rather than nats.go's default half-of-30s) so a pull waiting on a consumer that vanished detects two missed heartbeats in ~10s and enters recovery.

## 4. Consumer Recovery & Stream-Policy Traps

When a pull iterator errors or the consumer disappears, recover without losing unacked messages or replaying already-acked history:

1. **Track a local resume cursor** initialized from `AckFloor.Stream + 1`, updating `next = max(next, seq+1)` on settlement and pinning any `Nak`'d sequence until it settles via `Ack`/`Term`.
2. **Recreate missing durables carefully by retention policy**:
   - **`WorkQueuePolicy` streams MUST use `DeliverAllPolicy`.** NATS rejects `DeliverByStartSequencePolicy` on WorkQueue streams with `err_code 10101` (`consumer must be deliver all on workqueue stream`). Because WorkQueue streams delete acked messages, `DeliverAll` resumes at the exact unacked frontier.
   - **`LimitsPolicy` streams MUST use `DeliverByStartSequencePolicy`** at the resume cursor (`AckFloor.Stream + 1`) so recreating a vanished consumer does not replay the entire 72h stream.
3. **Never delete an incompatible consumer during runtime recovery**: If another pod (e.g., an older or reverted rollout) holds the durable name with a different config, back off and mark the bus unhealthy rather than deleting and fighting in a loop. Reserve incompatible-consumer migration strictly for startup (`ensureDurableConsumer`), handling concurrent creation races (`ErrConsumerExists`) by re-reading and binding if compatible.

## 5. Message Settlement, Heartbeats & Dead-Lettering

Every delivery must settle explicitly:

- **`Ack()`**: Processing succeeded (or duplicate safely absorbed).
- **`NakWithDelay(backoff)`**: Transient failure; use capped exponential backoff (never tight-loop `Nak()` with zero delay, which storms downstream dependencies).
- **`Term()`**: Permanent poison pill (unparseable JSON, invalid schema, permanently rejected domain error) that will never succeed on retry. Log and emit a metric before terminating.
- **`InProgress()` heartbeats**: Run a background ticker at `AckWait / 3` (e.g., every 2–3s for a 5–10s `AckWait`) while the handler runs, stopping and joining the ticker goroutine before settling.
- **No built-in DLQ**: NATS JetStream does not move failed messages to a dead-letter queue automatically. Setting `MaxDeliver` without a consumer watching `$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.<stream>.<consumer>` silently drops messages once attempts exhaust. Always pair `MaxDeliver` with an advisory watcher or explicit `Term()` + alert/sink handling.
- **Delayed continuation safety**: `pubsub.Message` has no snooze; a handler that defers work must never `Ack` the original message before publishing the delayed continuation (with a rotated `Nats-Msg-Id` so `DuplicateWindow` does not drop it). Hold the original with `InProgress()` heartbeats; if shutdown fires before publish succeeds, abort without acking so JetStream redelivers cleanly.
- **Delivery context lifetime**: Detach per-message handler contexts from the subscription setup context via `context.WithoutCancel(subCtx)` so subscription-setup timeouts never cancel in-flight deliveries; propagate OTel trace context from message headers.

## 6. Connection Resilience

Configure `nats.Connect` to survive broker restarts and credential rotations:

```go
opts := []nats.Option{
    nats.MaxReconnects(-1),
    nats.ReconnectWait(1 * time.Second),
    nats.RetryOnFailedConnect(true),
    nats.IgnoreAuthErrorAbort(), // survive credential rotation races without permanently closing
    nats.ClosedHandler(logConnClosed),
}
```

Without `nats.IgnoreAuthErrorAbort()`, `nats.go` permanently closes the connection after two consecutive authorization errors (e.g., during a broker secret rotation), wedging the pod until restart.

## 7. Canonical Pull Loop Pattern (Go)

```go
iter, err := cons.Messages(
    jetstream.PullMaxMessages(1),
    jetstream.PullHeartbeat(5 * time.Second),
)
if err != nil {
    return err
}
// Single goroutine: fetch one -> heartbeat InProgress while handling -> settle -> next.
for {
    msg, err := iter.Next()
    if err != nil {
        iter.Stop()
        if stopped() || nc.IsClosed() {
            return nil
        }
        var ok bool
        iter, ok = recoverConsumer(ctx, err) // probes durable & opens new iter; WorkQueue uses DeliverAll, Limits uses OptStartSeq
        if !ok {
            return nil
        }
        continue
    }
    handleWithHeartbeat(context.WithoutCancel(subCtx), msg)
}
```

## 8. Quick Verification Checklist

- [ ] 100% of JetStream publishes synchronously await `PubAck` (zero fire-and-forget); coalesced `MaxMsgsPerSubject: 1` (`DiscardOld`) streams carry signal-only pokes backed by durable state and monotonic sequence watermarks.
- [ ] Every JetStream subscription has a non-empty durable name and uses pull with `PullMaxMessages(1)` for serial handlers.
- [ ] `WorkQueue` recreation uses `DeliverAllPolicy`; `Limits` recreation uses `DeliverByStartSequencePolicy`.
- [ ] Handlers classify transient (`NakWithDelay`) vs permanent (`Term`) errors and run `InProgress` heartbeats for work exceeding `AckWait / 3`.
- [ ] `Nats-Msg-Id` is deterministic, stripped of wall-clock timestamps, and tenant/agent-scoped.
- [ ] `nats.IgnoreAuthErrorAbort()` and `nats.MaxReconnects(-1)` are configured on the client connection.
