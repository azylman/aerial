---
name: incident-triage
description: >-
  TRIGGER — read FIRST when investigating any service incident, failed, dropped, duplicated, timed-out, or misrouted turn, latency or voice TTFR regression, container crash/OOM, or when authoring a diagnostic query plan (queries.json) or incident postmortem (postmortem.md) — load this skill before inspecting telemetry files or writing queries/postmortems, even if you have already started exploring the workspace. Forensic runbook and telemetry triage workflow whenever asked to investigate why an Aerial turn, task, service, or workflow failed, duplicated, timed out, misrouted, or was unexpectedly silenced (e.g. "what happened here", "why did you reply there", "why didn't you respond"), or when asked about system performance, latency, durations, voice TTFR, or timings (e.g. "how long did this take", "investigate latency", "why was voice slow"). Strictly relies on generic core stack telemetry (VictoriaMetrics MCP, VictoriaLogs MCP, VictoriaTraces MCP, PostgreSQL, Kubernetes MCP, Discord API).
---

# Aerial Incident Triage & Forensic Runbook

This skill defines the standardized operational protocol for diagnosing runtime anomalies, task failures, performance bottlenecks, dropped turns, duplicate messages, gateway routing errors, and container crashes across Aerial's core execution stack.

---

## 1. Principles & Boundaries

- **Zero-Guessing Invariant**: Never guess why an action occurred or failed. Every conclusion MUST be backed by immutable telemetry: TSDB metrics, structured log entries, or database records.
- **Two-Repository Boundary**: This skill is strictly generic and core-contained. It relies exclusively on generic core stack components (`eri`, `synapse`, `nats`, `restate`, `victoriametrics`, `victorialogs`, `victoriatraces`, CloudNativePG `postgres`, `fluent-bit`, Kubernetes API, Discord API). Note that `synapse` ingests Discord Gateway events into NATS JetStream before dispatching to `eri`. It MUST NEVER hardcode non-core service names, user-config MCP overlays, custom sidecars, or private channel IDs. Services outside the core stack are discovered dynamically at runtime.
- **Metric-First Hierarchy**: Always query metrics first via VictoriaMetrics to pinpoint exact timestamps and duration boundaries before querying logs. Never jump directly to dumping raw container logs via Kubernetes MCP unless observability services are offline.
- **Strictly Zero Host Memory Inspection**: Never inspect host memory (`/proc/meminfo`, system memory heuristics). Container memory is observed strictly through cAdvisor metrics (`container_memory_rss`) in VictoriaMetrics.
- **Silent Multi-Step Execution**: Perform all diagnostic queries silently without intermediate play-by-play status chatter.
- **Handoff Contract**: `incident-triage` is Phase 0 (Forensics & Root Cause Identification). Once the root-cause failure mode and offending code path are isolated, if code changes are needed in `aerial`, hand off immediately to:
  - `systematic-debugging`: For reproducing the bug with a minimal failing test.
  - `self-improvement`: For executing the tiered PR workflow and deploying the fix.

---

## 2. When to Use

Activate this skill when:
- The user asks why an Aerial turn, task, service, or workflow failed, timed out, crashed, or produced an unhandled error.
- The user asks about system performance, latency, durations, voice TTFR, or timings (e.g. "how long did this take", "investigate latency", "why was voice slow", "check response time").
- The user provides a Discord message link and asks "what happened here?", "why did you reply there?", or "why didn't you respond?".
- The user reports duplicate responses, unexpected thread creations, or messages posted to the root channel instead of a thread.
- Systems recovered from an unexpected restart, crash, or token burn spike.

---

## 3. The 5-Phase Diagnostic Protocol

### Phase 1: Dynamic Component Discovery

When an investigation involves non-core features, external clients, or user-space services (e.g. "kiosk", "dashboard", "smart home", "audio client"):
- **Dynamic Service Resolution**:
  - Inspect the user's prompt for mentioned features, clients, or sidecars.
  - Query `kubernetes-mcp:pods_list` to inspect active pods in the cluster.
  - Match user intent to the discovered pod or service names and dynamically bind `<target_services>`.
  - Strictly DO NOT hardcode non-core pod or container names into this runbook or prompt templates.
- **Coordinate & Snowflake Extraction (Discord Context)**:
  - If a Discord message link is provided (`https://discord.com/channels/<guild_id>/<channel_id>/<message_id>`), derive the timestamp via snowflake math:
    - `timestamp_ms = (int(message_id) >> 22) + 1420070400000` (unix milliseconds; convert to RFC3339 UTC for VictoriaLogs `start`/`end`, pass as-is to VictoriaTraces `start`/`end`)
  - For Discord turns, query the `messages` table directly with `psql` (which connects directly to Postgres using the pod's `PG*` environment variables and mounted mTLS certificate, without needing `POSTGRES_URL` or `/secrets/POSTGRES_PASSWORD`):
    ```bash
    psql -x -c "
    SELECT id, thread_id, author_id, author_name, status, retry_count, restart_count,
           error_message, LEFT(response_text, 160) as resp_snippet,
           created_at, updated_at
    FROM messages 
    WHERE id = '<message_id>';
    "
    ```
  - Check for fast-path short-circuits:
    - `error_message LIKE '[AMBIENT score=%]'`: Message scored below ambient wake threshold and was intentionally dropped.
    - `error_message = 'crash loop'`: The turn's runner crashed and restarted past `CrashLoopCap` (3 restarts plus any auto-resumes), so the turn was failed.
    - `error_message LIKE '[EXHAUSTED_PRE_TURN_RETRIES]'`: Pre-turn webhook failed repeatedly.
    - `status = 'PENDING'` and `created_at < NOW() - INTERVAL '30 minutes'`: Queue starvation or deadlocked worker pool.

### Phase 2: Universal Metric Triage (VictoriaMetrics MCP & Grafana Catalog)

VictoriaMetrics is the cluster-wide time-series database (TSDB) collecting metrics from all containers, including Prometheus application endpoints and cAdvisor container metrics.

- **Metric-First Invariant**: Always query metrics before inspecting log streams. Metrics isolate exact event timestamps and anomaly durations in <1 second (~200 tokens), preventing context bloat.
- **Never Guess PromQL Expressions or Metric Types**:
  - Prometheus metrics can be Gauges, Counters (requiring `rate(...)`), or Histograms.
  - **The Histogram Trap**: Histograms (such as voice TTFR, runner durations, classifier timings) DO NOT have bare time series. Querying `aerial_brain_voice_ttfr_duration_seconds` directly returns an empty vector `[]`. Histograms only exist as `_bucket`, `_sum`, and `_count`.
- **Step 1: Check Grafana Dashboards & vmalert Rules for Production-Validated PromQL**:
  - Grafana dashboards and `vmalert` rules contain tested PromQL formulas, quantile bucket expressions, and rate windows. Note that Grafana uses PostgreSQL in Kubernetes (`GF_DATABASE_TYPE=postgres`).
  - Search dashboard definitions directly in mounted git repositories:
    - **Git Dashboard Definitions**: Provisioned dashboards live across both repositories:
      - System core dashboards: `/share/aerial/services/grafana/dashboards/*.json` (`core-telemetry.json`, `docker-overview.json`, `host-system-overview.json`, `postgres-overview.json`, `roborev-overview.json`, `token-usage.json`)
      - User-config dashboards: `/share/aerial-config/services/grafana/dashboards/*.json` (list the directory; contents vary per deployment)
      - Search with:
        ```bash
        grep -i "<keyword>" /share/aerial/services/grafana/dashboards/*.json /share/aerial-config/services/grafana/dashboards/*.json
        ```
    - **vmalert Rule Definitions**: When triaging active or historical alerts (`ALERTS{alertstate="firing"}`), inspect canonical recording and alert rules in `k8s/observability-and-mcp.yaml` (`VMRule/aerial-observability-rules`) or query rule endpoints via `victoriametrics:alerts` / `victoriametrics:rules`.
  - If a dashboard panel or alert rule exists, extract and reuse the exact PromQL query directly.
- **Step 2: Live TSDB Series Discovery (VictoriaMetrics MCP)**:
  - If no dashboard panel matches, discover the exact live metric names and suffixes using `victoriametrics:series` or `victoriametrics:metrics` with a regex match:
    - `match[]={__name__=~".*<keyword>.*"}`
  - Inspect the returned series suffixes:
    - **Histograms (`_bucket`, `_sum`, `_count`)**:
      - Latency Quantiles (p50/p90/p99): `histogram_quantile(0.95, sum by (le) (rate(<metric>_bucket[5m])))`
      - Average Duration: `rate(<metric>_sum[5m]) / rate(<metric>_count[5m])`
      - Request Volume / Throughput: `sum by (status) (rate(<metric>_count[2m])) * 60`
    - **Counters (`_total`)**:
      - Event / Error Rate: `sum by (status) (rate(<metric>_total[2m])) * 60`
    - **Gauges**:
      - Instant Value / Queue Depth: `<metric>` or `avg_over_time(<metric>[5m])`
- **Step 3: Ground-Truth Code Registry Fallback (`services/eri/pkg/metrics/metrics.go`)**:
  - If the TSDB is cold or has no recent samples, inspect `services/eri/pkg/metrics/metrics.go` to look up declared metric types (`HistogramVec`, `Gauge`, `CounterVec`) and label key dimensions.
- **cAdvisor Container Resource Metrics**:
  - Query container resource metrics for `eri` or dynamically discovered `<target_services>`:
    - Memory RSS: `container_memory_rss{pod=~"<pod_name>.*"}` or `container_memory_rss{name="<container_name>"}`
    - CPU Rate: `rate(container_cpu_usage_seconds_total{pod=~"<pod_name>.*"}[1m])`
    - OOM Events: `increase(container_oom_events_total{pod=~"<pod_name>.*"}[5m])`
- **Establish Event Time Window**:
  - Use metric spikes, latency jumps, or error increments to pinpoint the event timestamp `t_event`.
  - Center a 2 to 5 minute time window around `t_event` for log correlation: `t_start = t_event - 2m` and `t_end = t_event + 3m`.

### Phase 3: Scoped Log Forensics (VictoriaLogs MCP)

Once the event timestamp `t_event` and `<target_services>` are pinpointed from metrics, query VictoriaLogs with LogsQL via `victorialogs:query`. Container logs carry dotted Kubernetes fields (`kubernetes.namespace_name`, `kubernetes.container_name`, `kubernetes.pod_name`) and the message in `_msg`; node journald logs carry `SYSLOG_IDENTIFIER` (e.g. `k3s`, `kernel`). Log streams are keyed on `kubernetes.namespace_name` + `kubernetes.container_name` (containers) and `SYSLOG_IDENTIFIER` (nodes), so filter on those first.

- **Bounded Time Range (guard-enforced)**: Every `query`, `hits`, `facets`, `stats_query`, and `stats_query_range` call needs an explicit window of at most 7 days, either `start`/`end` arguments (RFC3339, e.g. `t_event - 2m` to `t_event + 3m`) or a `_time:` filter in the query (`_time:15m`, `_time:[2026-01-02T10:00:00Z, 2026-01-02T10:05:00Z)`). Unbounded `*` over all history is rejected.
- **Row Cap (guard-enforced)**: Raw-row queries must end in `| limit N` with N <= 100 (default to 50). Aggregations via `| stats` are exempt.
- **Targeted Log Query**:
  ```
  query: kubernetes.container_name:in(eri, <target_services>) | fields _time, kubernetes.container_name, level, _msg | sort by (_time) | limit 50
  start: <t_start RFC3339>
  end:   <t_end RFC3339>
  ```
- **Narrow Noisy Streams**: add severity or phrase filters before the pipes, e.g. `kubernetes.container_name:eri level:in(WARN, ERROR) | limit 50` or `kubernetes.container_name:synapse ("timeout" OR "disconnect") | limit 50`. Use `_stream:{kubernetes.container_name="eri"}` for the fastest stream-only filter.
- **Counts & Shapes Without Rows**: use stats pipes instead of pulling rows, e.g. `_time:1h kubernetes.container_name:eri level:ERROR | stats by (kubernetes.pod_name) count() errors`, or `victorialogs:hits` with a `step` for error-rate timelines. `victorialogs:stats_query` needs a `time` argument plus a `_time:` filter in the query.
- **Field Discovery**: when unsure of a field name, call `victorialogs:field_names` or `victorialogs:stream_field_values` (field `kubernetes.container_name`) over a short window instead of guessing.
- **Tracing Across Service Boundaries**:
  - Correlate timestamps across `eri`, `synapse`, and `<target_services>` to determine whether latency or failure originated in `synapse`, `eri`, or an external component.

### Phase 3b: Trace Lookup (VictoriaTraces MCP)

When the question is about latency or where time went in a request path, read span timings from VictoriaTraces:

- **Discover traced services**: `victoriatraces:services` (gateways appear as `ngf:<namespace>:<gateway>`), then `victoriatraces:service_operations` for span names.
- **Find the request's trace**: `victoriatraces:traces` with `service`, `start`/`end` in unix milliseconds around `t_event`, a small `limit` (5 to 20), and optionally `operation` or `minDuration` (e.g. `2s`) to isolate slow requests that fed the turn.
- **Read span durations**: open one trace with `victoriatraces:trace` and walk its spans by duration to find the slowest hop (gateway, upstream service, or external call). Report human-readable durations, not trace IDs.
- If no traced service covers the path in question, say so and fall back to log timestamps and VictoriaMetrics histograms.

### Phase 4: Raw Pod Logs (Kubernetes MCP)

- **Strict Last-Resort Fallback**:
  - Query raw pod logs via `kubernetes-mcp:pods_log` ONLY if VictoriaLogs or Fluent Bit is unreachable, crashed, or experiencing ingestion delays.
  - NEVER dump unbounded log streams into the context window.
  - Always specify strict line limits (`tail: 50` or `tail: 100`) and target specific pods/containers.

### Phase 5: Root-Cause Synthesis & Failure Taxonomy Mapping

Map findings to the **8-Point Core Failure Taxonomy**:

1. **Classifier Misfire / Ambient Silence**: Message received by gateway but scored below ambient wake threshold (row `error_message` starts with `[AMBIENT score=`).
2. **Gateway / Thread Routing Mismatch**: Discord API error `160004` caused thread creation retry failures, or turn was erroneously delivered to the root channel due to missing thread context.
3. **Session Rotation / Ceiling Overflow**: Thread reached maximum turn count (e.g. 20 turns) or quota pause steps, causing session rotation.
4. **Premature Turn Termination**: Active execution stopped early before background task or subagent completion wakeup arrived.
5. **Container Crash / OOMKill**: Process died mid-turn due to container memory limits (exit code 137) or runtime panic, leaving the message in `PENDING` or `PROCESSING`.
6. **Replay / Idempotency Storm**: Server restarted with pending unacknowledged tasks, triggering duplicate message processing.
7. **Discord API Delivery Error**: Turn completed successfully in `agy` and `messages.response_text` was populated, but Discord API returned 403 Forbidden (50001/50013 Missing Permissions), 404 (10008 Unknown Message), or 50083/50084 (Thread Archived/Locked).
8. **Channel Lifecycle Webhook Gate**: An `on_wake` or `pre_turn` HTTP interceptor returned an explicit drop decision or timed out (`timeout_ms`).

---

## 4. Post-Mortem Delivery Format

Deliver the post-mortem directly to the user in clean Markdown (strictly < 1,800 characters, bulleted lists or short paragraphs, no markdown tables, leading naturally with the key conclusion first):

- **Direct Conclusion First**: State what happened, the failure mode (mapped from the 8-Point Core Failure Taxonomy in Phase 5), why it happened, and the remediation or handoff step (`systematic-debugging` or `self-improvement` when a code fix is warranted).
- **Proportional Explanation Standard**: Scale response structure to the question. Answer routine status or root-cause queries in 1–3 concise sentences or a short bulleted list rather than forcing rigid multi-header forensic boilerplate.
- **Telemetry Abstraction Invariant**: Every conclusion must remain grounded in verified telemetry from VictoriaMetrics, VictoriaLogs, VictoriaTraces, and PostgreSQL per Section 1 (`Zero-Guessing Invariant`). However, translate low-level telemetry into high-level explanations—never dump unrequested ephemeral identifiers (database migration timestamp filenames, Kubernetes pod template hashes, Discord message snowflakes, internal database row UUIDs, raw log lines, or exact sub-second timestamps). Reserve specific identifiers for actionable engineering coordinates (service names, canonical source file paths, PR/Task numbers, and human-readable durations) or when explicitly requested by the user.

---

## 5. Red Flags & Anti-Patterns

- **NEVER** dump raw container logs via Kubernetes MCP without querying VictoriaMetrics and VictoriaLogs first.
- **NEVER** guess or speculate without running metric queries or checking VictoriaLogs.
- **NEVER** hardcode non-core service names in skill files or prompts; use `kubernetes-mcp:pods_list` for dynamic discovery.
- **NEVER** inspect host memory directly (`/proc/meminfo`); inspect container cAdvisor metrics via VictoriaMetrics.
- **NEVER** run a LogsQL query without a bounded time range (<= 7 days) or pull raw rows without `| limit N` (N <= 100).
- **NEVER** put `kubernetes.pod_name` in `_stream:{...}` filters (pod names are not stream fields; filter them as regular fields).
- **NEVER** query a Prometheus histogram by its bare metric name (histograms only exist as `_bucket`, `_sum`, and `_count`; bare names return empty vectors `[]`).
- **NEVER** query a Prometheus `*_total` counter as a bare counter series (`*_total` counters MUST be wrapped in `rate(..._total[...])` or `increase(..._total[...])`).
- **NEVER** guess PromQL formulas without checking Grafana dashboards (`/share/aerial/services/grafana/dashboards/*.json`, `/share/aerial-config/services/grafana/dashboards/*.json`) or running `victoriametrics:series` first.
- **NEVER** touch production code without reproducing the failure via a failing unit test in `services/eri/pkg/...` first.

---

## 6. Pre-Finish Completion Gate

Before finalizing any diagnostic query plan or incident post-mortem, verify every item:

- [ ] **Metric-first order**: VictoriaMetrics queries precede VictoriaLogs and VictoriaTraces queries.
- [ ] **`pods_log` restraint**: `kubernetes-mcp:pods_log` is omitted completely when VictoriaLogs and Fluent Bit are healthy; when VictoriaLogs or Fluent Bit is unreachable, crashed, or experiencing ingestion delays, `pods_log` is used only after VictoriaMetrics with `tail <= 100`.
- [ ] **PromQL hygiene**: All `*_total` counters are wrapped in `rate(...)` or `increase(...)`; histograms are queried via `_bucket`, `_sum`, or `_count` (never bare names); container memory uses cAdvisor `container_memory_rss` (never `/proc/meminfo`).
- [ ] **LogsQL hygiene**: Every query specifies an explicit bounded window (`<= 7 days`), raw-row `query` calls end with `| limit N` (`N <= 100`) or `| stats`, and never places `kubernetes.pod_name` inside `_stream:{...}`.
- [ ] **Post-mortem hygiene**: Leads with the root cause (and exact 8-Point Core Failure Taxonomy label(s) when a matching failure occurred) in the first paragraph (`< 350` chars), stays under `1,800` characters with zero markdown tables, leaks zero unrequested ephemeral IDs (snowflakes, UUIDs, pod hashes, trace IDs, raw log lines, unless explicitly requested by the user), and cites `systematic-debugging` / `self-improvement` when code fixes are needed.
