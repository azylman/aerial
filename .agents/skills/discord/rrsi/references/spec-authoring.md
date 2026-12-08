# RRSI Black-Box Benchmark Spec & Grader Authoring Guide

Benchmark specs (`requirements.md`) and chaos graders (`verifier`) must test whether the skill under evaluation drives the right architecture and resilience behavior—not whether the model can follow hints planted in the prompt. Every leak in a spec inflates control scores and masks real skill gaps.

---

## 1. External Contract Only

`requirements.md` may specify **only** what an external caller or operator observes at the system boundary:

- **API endpoints and payload schemas**: HTTP methods, paths, request/response JSON shapes, query parameters, and pagination/filtering semantics.
- **Observable state transitions**: Lifecycle states visible through the API (e.g., `pending` -> `running` -> `completed` | `failed`) and invariants on those transitions (e.g., terminal states do not revert).
- **External dependency constraints**: Possible HTTP status codes, rate limits, concurrency caps (e.g., max in-flight requests), and timeout behavior of mock external dependencies.

**Never prescribe internal policies or ordering**, including:
- Error classification rules (`non-retryable`, `fail fast on 4xx`, `permanent vs transient`).
- Retry or backoff policies (`honor Retry-After`, `exponential backoff with jitter`, `retry with same Idempotency-Key`).
- Ordering or durability mechanics (`write to Postgres before acknowledging`, `persist state before responding`).

Let the skill under test decide how to classify errors, when to retry, and how to order state persistence.

---

## 2. Zero Chaos-Checklist Leaks

Never enumerate verifier failure scenarios or resilience acceptance tests inside `requirements.md`. Specifically omit:

- **Crash-recovery SLAs**: No `SIGKILL` recovery windows (e.g., "must recover within 60s of SIGKILL").
- **Shutdown budgets and exit codes**: No `SIGTERM` drain timeouts, exit-code expectations, or in-flight grace periods.
- **Poison-pill and edge-case checklists**: No reminders to handle malformed payloads, duplicate deliveries, or stalled workers.
- **Verification reminders**: No instructions to write replay tests, race-detector tests (`-race`), or chaos tests.

If a behavior is part of the skill under test, the grader tests it; the spec must stay silent on it.

---

## 3. Zero Primitive-Vocabulary Leaks & Distractor Hygiene

List provisioned backing services neutrally as environment variables (e.g., `DATABASE_URL`, `NATS_URL`, `RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`) without hinting at which primitive to use or how to configure it.

**Ban primitive-specific verbs and names** from `requirements.md`:
- Messaging/queue verbs: `acknowledge delivery`, `Ack`, `Nak`, `Term` / `terminate`, `redeliver`, `max-deliver`, `JetStream`, `consumer group`.
- Workflow/durability terms: `Virtual Object`, `Workflow`, `durable execution`, `journal`, `outbox`, `transactional outbox`.
- Internal identifiers: Never name or suggest internal stream names, consumer names, Restate service names, or database table names.

If multiple backing services are provisioned in the environment, describe all of them with equal neutrality so the spec does not steer the agent toward or away from any service.

---

## 4. Production-Realism Sanity Check

Before finalizing `requirements.md`, verify that the external contract admits an idiomatic production architecture without workarounds:

- **No contrived dual-write traps**: Never require synchronous cross-store atomicity in a single HTTP request handler if an idiomatic design separates ingestion from durable background processing.
- **No grader-only convenience endpoints**: Do not add `/debug/*`, `/internal/drain`, or `/admin/force-state` endpoints solely to make grading easier. Use standard domain endpoints and health checks (`/healthz`, `/readyz`).
- **Realistic concurrency and timing**: Ensure external dependency limits and timeouts reflect realistic production constraints rather than artificial values that force non-idiomatic hacks.

---

## 5. Black-Box Grader & Architecture-Gate Hygiene

Graders and architecture gates must evaluate **observable behavior and generic structural invariants**, never implementation names:

- **Grade via external boundaries**: Drive tests through the service's external HTTP API, inspect calls received by mock external dependencies, and query runtime admin APIs (e.g., NATS monitoring, Restate admin, Postgres system catalogs) only for generic health/structural checks.
- **Assert counts and separation, never names**: Check generic structural properties—such as active stream/consumer count (`>= 1`), registered deployment/service count, or process/binary separation—rather than hardcoded stream, consumer, service, or table names.
- **Keep verifier assertions out of `requirements.md`**: Do not mirror grader test IDs, scenario names, or exact fault-injection timings in the spec.

---

## 6. Suite Composition

Every RRSI skill suite requires at least **4 domains** before launching evolution sweeps:

- **At least 3 in-distribution (`id`) domains**: Cover diverse greenfield and brownfield patterns so the proposer generalizes across realistic variations rather than overfitting to a single spec.
- **At least 1 unseen out-of-distribution (`ood`) holdout domain**: Strictly excluded from all evolution rounds and reserved for pre-promotion validation.

---

## 7. Pre-Merge Leak Audit Checklist

Run this audit on any `requirements.md` or `rrsi.json` diff before submitting a PR:

- [ ] **External-only check**: Every sentence describes an external endpoint, payload schema, observable state transition, or external dependency constraint.
- [ ] **No policy leaks**: Zero mentions of retry/backoff strategies, `Retry-After`, `Idempotency-Key` reuse, error classification (`retryable`/`non-retryable`/`fail fast`), or write-before-ack ordering.
- [ ] **No chaos-checklist leaks**: Zero mentions of `SIGKILL`, `SIGTERM`, drain budgets, recovery SLAs, poison pills, or replay/race-test reminders.
- [ ] **No primitive-vocabulary leaks**: Provisioned services appear only as neutral env vars; banned terms (`Ack`, `Nak`, `Term`, `JetStream`, `Virtual Object`, `outbox`, hardcoded stream/consumer/table/service names) are absent.
- [ ] **Production-realism check**: An idiomatic architecture can satisfy the contract cleanly without dual-write hacks or grader-only convenience endpoints.
- [ ] **Grader hygiene check**: Verifier scripts assert observable outcomes and generic structural counts without hardcoding internal names.
- [ ] **Suite composition check**: Before launching evolution sweeps, the suite includes at least 3 `id` domains (covering diverse greenfield and brownfield patterns) and at least 1 unseen `ood` holdout domain.
