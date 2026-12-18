// Wire types for the console /api/* endpoints. Each interface mirrors the JSON tags of the Go
// response structs in services/console (main.go, handlers.go, config.go) field for field.
//
// Mapping rules:
//   - `omitempty` / `omitzero` scalars, slices, maps and pointers are optional (`?`).
//   - `time.Time` with `omitempty` is still always emitted by encoding/json (structs are never
//     "empty"), so those fields stay required; only pointers and `omitzero` make times optional.
//   - Slices without `omitempty` that the handler does not normalise may arrive as `null`.
//   - Everything is readonly: poll results are immutable snapshots shared by reference.

/** RFC 3339 timestamp as emitted by Go's time.Time JSON marshaller. */
export type IsoTimestamp = string;

// ---- /api/status (main.go: ClusterResponse) ----

export interface ServiceStatus {
  readonly name: string;
  readonly status: string;
  readonly uptime_seconds: number;
  readonly last_check_time: IsoTimestamp;
}

export type PipelineState = 'completed' | 'active' | 'pending' | 'failed';

export interface MatrixJobChip {
  readonly name: string;
  readonly status: PipelineState | (string & {});
  readonly conclusion?: string;
  readonly duration?: string;
  readonly type?: 'ci' | 'container' | (string & {});
}

export interface DeploymentStep {
  readonly name: string;
  readonly icon: string;
  readonly status: PipelineState | (string & {});
}

export interface DeploymentStatus {
  readonly id: string;
  readonly service: string;
  readonly repository?: string;
  readonly commit: string;
  readonly commit_msg?: string;
  readonly commit_time?: IsoTimestamp;
  readonly stage: string;
  readonly progress: number;
  readonly steps: readonly DeploymentStep[] | null;
  readonly matrix_jobs?: readonly MatrixJobChip[];
  readonly html_url?: string;
  readonly started_at: IsoTimestamp;
}

export interface ActiveTaskStatus {
  readonly id: string;
  readonly thread_id: string;
  readonly session_id?: string;
  readonly author_name: string;
  readonly prompt: string;
  readonly summary: string;
  readonly status: string;
  readonly retry_count: number;
  readonly trigger_type: string;
  readonly created_at: IsoTimestamp;
  readonly started_at: IsoTimestamp;
  readonly agent?: string;
}

export interface ClusterResponse {
  readonly system_time: IsoTimestamp;
  readonly cluster_status: string;
  readonly active_tasks_count: number;
  readonly active_tasks: readonly ActiveTaskStatus[];
  readonly services: readonly ServiceStatus[];
  readonly deployments: readonly DeploymentStatus[];
  readonly ongoing_deploy: string;
  readonly is_deploying: boolean;
  readonly configured_agents?: readonly string[];
}

// ---- /api/facts (handlers.go: FactsAPIResponse) ----

export interface FactItem {
  readonly id: number;
  readonly fact_text: string;
  readonly reinforce_count: number;
  readonly last_reinforced_at?: IsoTimestamp;
  readonly created_at: IsoTimestamp;
  readonly agent?: string;
}

export interface FactsAPIResponse {
  readonly facts: readonly FactItem[];
  readonly total: number;
  readonly limit: number;
  readonly offset: number;
  readonly status?: string;
  readonly error?: string;
}

// ---- /api/schedules (handlers.go: SchedulesAPIResponse) ----

export interface ScheduleSummaryMetrics {
  readonly total_active: number;
  readonly cron_count: number;
  readonly one_shot_count: number;
  readonly total_runs_24h: number;
  readonly success_rate_24h: number;
}

export interface CronSchedule {
  readonly id: string;
  readonly target_id?: string;
  readonly channel_id: string;
  readonly title_prefix: string;
  readonly cron_expr: string;
  readonly cron_description: string;
  readonly prompt: string;
  readonly timezone: string;
  readonly next_run_at: IsoTimestamp;
  readonly enabled: boolean;
  readonly created_at: IsoTimestamp;
  readonly agent?: string;
}

export interface OneShotSchedule {
  readonly id: string;
  readonly thread_id: string;
  readonly prompt: string;
  readonly run_at: IsoTimestamp;
  readonly created_at: IsoTimestamp;
  readonly agent?: string;
}

export interface SchedulesAPIResponse {
  readonly status: string;
  readonly system_time: IsoTimestamp;
  readonly summary: ScheduleSummaryMetrics;
  readonly crons: readonly CronSchedule[];
  readonly one_shots: readonly OneShotSchedule[];
  readonly error?: string;
}

// ---- /api/schedules/runs (handlers.go: ScheduleRunsAPIResponse) ----

export interface ScheduleRun {
  readonly id: string;
  readonly schedule_id: string;
  readonly schedule_type: string;
  readonly message_id?: string;
  readonly target_id?: string;
  readonly thread_id?: string;
  readonly title?: string;
  readonly prompt: string;
  readonly status: string;
  readonly started_at: IsoTimestamp;
  readonly completed_at?: IsoTimestamp;
  readonly duration_ms: number;
  readonly error?: string;
  readonly agent?: string;
}

export interface ScheduleRunsAPIResponse {
  readonly status: string;
  readonly total: number;
  readonly limit: number;
  readonly offset: number;
  readonly runs: readonly ScheduleRun[];
  readonly error?: string;
}

// ---- /api/builds and /api/builds/{id} (handlers.go) ----

export interface VanadisChunkDTO {
  readonly id: string;
  readonly build_id: string;
  readonly chunk_index: number;
  readonly repo?: string;
  readonly title: string;
  readonly instructions?: string;
  readonly target_files?: readonly string[];
  readonly target_symbols?: readonly string[];
  readonly effort?: string;
  readonly acceptance_criteria?: readonly string[];
  readonly depends_on?: readonly string[];
  readonly status: string;
  readonly pr_number?: number;
  readonly started_at: IsoTimestamp;
  readonly completed_at: IsoTimestamp;
  readonly created_at: IsoTimestamp;
  readonly updated_at: IsoTimestamp;
  readonly agent?: string;
}

export interface VanadisBuildDTO {
  readonly id: string;
  readonly thread_id: string;
  readonly tier: number;
  readonly title: string;
  readonly objective: string;
  readonly shared_context?: string;
  readonly status: string;
  readonly status_message_id?: string;
  readonly created_at: IsoTimestamp;
  readonly updated_at: IsoTimestamp;
  readonly queue_state?: string;
  readonly total_chunks?: number;
  readonly completed_chunks?: number;
  readonly running_chunks?: number;
  readonly pending_chunks?: number;
  readonly failed_chunks?: number;
  readonly chunks?: readonly VanadisChunkDTO[];
  readonly agent?: string;
}

export interface BuildsAPIResponse {
  readonly status: string;
  readonly total: number;
  readonly running_count: number;
  readonly queued_count: number;
  readonly completed_count: number;
  readonly builds: readonly VanadisBuildDTO[];
  readonly error?: string;
}

export interface BuildDetailAPIResponse {
  readonly status: string;
  readonly build?: VanadisBuildDTO;
  readonly chunks: readonly VanadisChunkDTO[];
  readonly entry?: VanadisBuildDTO;
  readonly error?: string;
}

// ---- Docket (read-only task tracker, proxied from docket-mcp) ----

/** docket-mcp's TaskSummary: one graph node with its edge ids. */
export interface DocketTaskSummaryDTO {
  readonly id: number;
  readonly title: string;
  readonly status: string;
  readonly parent_id?: number;
  readonly blocked_by?: readonly number[];
  readonly blocks?: readonly number[];
}

/** docket-mcp's ScoredTaskSummary: one semantic search hit. */
export interface DocketScoredTaskDTO {
  readonly id: number;
  readonly title: string;
  readonly status: string;
  readonly parent_id?: number;
  readonly score: number;
}

/** docket-mcp's TaskComment. */
export interface DocketTaskCommentDTO {
  readonly id: number;
  readonly author?: string;
  readonly comment: string;
  readonly created_at: IsoTimestamp;
}

/** docket-mcp's HydratedTask: one task with its neighbours and comments. */
export interface DocketTaskDTO {
  readonly id: number;
  readonly title: string;
  readonly status: string;
  readonly description?: string;
  readonly created_at: IsoTimestamp;
  readonly updated_at: IsoTimestamp;
  readonly closed_at?: IsoTimestamp;
  readonly parent?: DocketTaskSummaryDTO;
  readonly subtasks?: readonly DocketTaskSummaryDTO[];
  readonly blocks?: readonly DocketTaskSummaryDTO[];
  readonly blocked_by?: readonly DocketTaskSummaryDTO[];
  readonly related?: readonly DocketTaskSummaryDTO[];
  readonly comments?: readonly DocketTaskCommentDTO[];
}

/** The `status` query value both list and search accept. */
export type DocketStatusFilter = 'open' | 'completed' | 'wont_do' | 'all';

export interface DocketTasksAPIResponse {
  readonly status: string;
  readonly tasks: readonly DocketTaskSummaryDTO[];
  readonly error?: string;
}

export interface DocketSearchAPIResponse {
  readonly status: string;
  readonly results: readonly DocketScoredTaskDTO[];
  readonly error?: string;
}

export interface DocketTaskDetailAPIResponse {
  readonly status: string;
  readonly task?: DocketTaskDTO;
  readonly error?: string;
}

/**
 * Client-side result of one task-detail fetch: the requested id and its task, or `task: null`
 * when the console answered 404 for it. Carrying the id lets the drawer tell "not found" for this
 * task apart from a stale lookup of the task it showed before.
 */
export interface DocketTaskLookup {
  readonly id: number;
  readonly task: DocketTaskDTO | null;
}

// ---- /api/entities/graph (coven GET /entities/graph) ----

export interface EntityGraphFact {
  readonly id: number;
  readonly entity_id: number;
  readonly fact_id: number;
  readonly fact_text: string;
  readonly source_thread_id: string;
  readonly created_at: IsoTimestamp;
  readonly updated_at: IsoTimestamp;
}

export interface EntityGraphNode {
  readonly id: number;
  readonly canonical_name: string;
  readonly kind: string;
  readonly summary: string;
  readonly source_agent: string;
  readonly aliases: readonly string[];
  readonly facts: readonly EntityGraphFact[];
  readonly updated_at: IsoTimestamp;
}

export interface EntityGraphEdge {
  readonly id: number;
  readonly source_entity_id: number;
  readonly target_entity_id: number;
  readonly source_name: string;
  readonly target_name: string;
  readonly relation: string;
  readonly notes: string;
  readonly updated_at: IsoTimestamp;
}

export interface EntityGraphAPIResponse {
  readonly entities: readonly EntityGraphNode[];
  readonly edges: readonly EntityGraphEdge[];
  readonly status: string;
  readonly error?: string;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function asString(value: unknown, fallback = ''): string {
  return typeof value === 'string' ? value : fallback;
}

function asFiniteNumber(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null;
}

function parseEntityGraphFact(raw: unknown): EntityGraphFact | null {
  if (!isRecord(raw)) return null;
  const id = asFiniteNumber(raw['id']);
  const entityId = asFiniteNumber(raw['entity_id']);
  const factId = asFiniteNumber(raw['fact_id']);
  if (id === null || entityId === null || factId === null) return null;
  return {
    id,
    entity_id: entityId,
    fact_id: factId,
    fact_text: asString(raw['fact_text']),
    source_thread_id: asString(raw['source_thread_id']),
    created_at: asString(raw['created_at']),
    updated_at: asString(raw['updated_at']),
  };
}

function parseEntityGraphNode(raw: unknown): EntityGraphNode | null {
  if (!isRecord(raw)) return null;
  const id = asFiniteNumber(raw['id']);
  const canonicalName = asString(raw['canonical_name']);
  if (id === null || canonicalName === '') return null;
  const rawAliases = Array.isArray(raw['aliases']) ? raw['aliases'] : [];
  const aliases: string[] = [];
  for (const item of rawAliases) {
    if (typeof item === 'string' && item !== '') aliases.push(item);
  }
  const rawFacts = Array.isArray(raw['facts']) ? raw['facts'] : [];
  const facts: EntityGraphFact[] = [];
  for (const item of rawFacts) {
    const parsed = parseEntityGraphFact(item);
    if (parsed !== null) facts.push(parsed);
  }
  return {
    id,
    canonical_name: canonicalName,
    kind: asString(raw['kind'], 'other'),
    summary: asString(raw['summary']),
    source_agent: asString(raw['source_agent']),
    aliases,
    facts,
    updated_at: asString(raw['updated_at']),
  };
}

function parseEntityGraphEdge(raw: unknown): EntityGraphEdge | null {
  if (!isRecord(raw)) return null;
  const id = asFiniteNumber(raw['id']);
  const sourceEntityId = asFiniteNumber(raw['source_entity_id']);
  const targetEntityId = asFiniteNumber(raw['target_entity_id']);
  const relation = asString(raw['relation']);
  if (id === null || sourceEntityId === null || targetEntityId === null || relation === '') return null;
  return {
    id,
    source_entity_id: sourceEntityId,
    target_entity_id: targetEntityId,
    source_name: asString(raw['source_name']),
    target_name: asString(raw['target_name']),
    relation,
    notes: asString(raw['notes']),
    updated_at: asString(raw['updated_at']),
  };
}

/**
 * Runtime boundary normalizer for GET /api/entities/graph. Safely narrows `unknown` JSON without
 * unsafe casts, drops malformed items cleanly, and guarantees array fields are never null.
 */
export function parseEntityGraphResponse(raw: unknown): EntityGraphAPIResponse {
  if (!isRecord(raw)) {
    throw new Error('Invalid entity graph response payload');
  }
  const rawEntities = Array.isArray(raw['entities']) ? raw['entities'] : [];
  const entities: EntityGraphNode[] = [];
  for (const item of rawEntities) {
    const parsed = parseEntityGraphNode(item);
    if (parsed !== null) entities.push(parsed);
  }
  const rawEdges = Array.isArray(raw['edges']) ? raw['edges'] : [];
  const edges: EntityGraphEdge[] = [];
  for (const item of rawEdges) {
    const parsed = parseEntityGraphEdge(item);
    if (parsed !== null) edges.push(parsed);
  }
  const error = typeof raw['error'] === 'string' && raw['error'] !== '' ? raw['error'] : undefined;
  return {
    entities,
    edges,
    status: asString(raw['status'], 'ok'),
    ...(error !== undefined ? { error } : {}),
  };
}
