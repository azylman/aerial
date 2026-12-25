-- Aerial Brain PostgreSQL Schema
-- Declarative Schema Managed by Ariga Atlas
-- Note: 'vector' extension is managed by base database / migrations

-- Messages Table
CREATE TABLE IF NOT EXISTS messages (
    id TEXT,
    row_id BIGSERIAL,
    agent TEXT NOT NULL DEFAULT 'aerial',
    thread_id TEXT NOT NULL DEFAULT '',
    guild_id TEXT NOT NULL DEFAULT '',
    author_id TEXT NOT NULL DEFAULT '',
    author_name TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL DEFAULT '',
    prompt_context TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'PENDING',
    retry_count INTEGER NOT NULL DEFAULT 0,
    restart_count INTEGER NOT NULL DEFAULT 0,
    effort TEXT NOT NULL DEFAULT '',
    error_message TEXT,
    response_text TEXT,
    conversation_id TEXT NOT NULL DEFAULT '',
    channel_id TEXT NOT NULL DEFAULT '',
    channel_name TEXT NOT NULL DEFAULT '',
    thread_name TEXT NOT NULL DEFAULT '',
    author_global_name TEXT NOT NULL DEFAULT '',
    author_bot BOOLEAN NOT NULL DEFAULT FALSE,
    is_admin BOOLEAN NOT NULL DEFAULT FALSE,
    mentions TEXT[] NOT NULL DEFAULT '{}',
    mention_user_ids TEXT[] NOT NULL DEFAULT '{}',
    mention_role_ids TEXT[] NOT NULL DEFAULT '{}',
    replying_to_author TEXT NOT NULL DEFAULT '',
    replying_to_content TEXT NOT NULL DEFAULT '',
    attachments TEXT[] NOT NULL DEFAULT '{}',
    model TEXT NOT NULL DEFAULT '',
    duration_ms BIGINT NOT NULL DEFAULT 0,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    thinking_tokens INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    turn_id TEXT NOT NULL DEFAULT '',
    traceparent TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (agent, id),
    CONSTRAINT uq_messages_agent_row_id UNIQUE (agent, row_id)
);

CREATE INDEX IF NOT EXISTS idx_messages_agent_status_created_at ON messages(agent, status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_messages_agent_thread_row_id ON messages(agent, thread_id, row_id);
CREATE INDEX IF NOT EXISTS idx_messages_agent_row_id ON messages(agent, row_id);
CREATE INDEX IF NOT EXISTS idx_messages_thread_status ON messages(thread_id, status);
CREATE INDEX IF NOT EXISTS idx_messages_admin_completed ON messages(status, is_admin, updated_at);
CREATE INDEX IF NOT EXISTS idx_messages_agent_turn_id ON messages (agent, turn_id) WHERE turn_id <> '';

-- Sessions Table
CREATE TABLE IF NOT EXISTS sessions (
    agent TEXT NOT NULL DEFAULT 'aerial',
    session_id TEXT NOT NULL,
    conversation_id TEXT NOT NULL DEFAULT '',
    previous_conversation_id TEXT NOT NULL DEFAULT '',
    turn_count INTEGER NOT NULL DEFAULT 0,
    summary TEXT NOT NULL DEFAULT '',
    last_summarized_message_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (agent, session_id)
);

-- Dispatches Table
CREATE TABLE IF NOT EXISTS dispatches (
    id TEXT PRIMARY KEY,
    row_id BIGSERIAL,
    agent TEXT NOT NULL DEFAULT 'aerial',
    source TEXT NOT NULL DEFAULT '',
    session_id TEXT NOT NULL DEFAULT '',
    conversation_id TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL DEFAULT '',
    vanadis_chunk_id TEXT NOT NULL DEFAULT '',
    card_key TEXT NOT NULL DEFAULT '',
    tool_profile TEXT NOT NULL DEFAULT '',
    prompt TEXT NOT NULL DEFAULT '',
    prompt_context TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    effort TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'PENDING',
    retry_count INTEGER NOT NULL DEFAULT 0,
    restart_count INTEGER NOT NULL DEFAULT 0,
    error_message TEXT,
    response_text TEXT,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    thinking_tokens INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    turn_id TEXT NOT NULL DEFAULT '',
    traceparent TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_dispatches_agent_row_id UNIQUE (agent, row_id)
);

CREATE INDEX IF NOT EXISTS idx_dispatches_agent_status_created_at ON dispatches(agent, status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_dispatches_session_status ON dispatches(session_id, status);
CREATE INDEX IF NOT EXISTS idx_dispatches_agent_session_row_id ON dispatches(agent, session_id, row_id);
CREATE INDEX IF NOT EXISTS idx_dispatches_agent_turn_id ON dispatches (agent, turn_id) WHERE turn_id <> '';

-- Extraction Watermarks Table
CREATE TABLE IF NOT EXISTS extraction_watermarks (
    thread_id TEXT NOT NULL,
    agent TEXT NOT NULL DEFAULT 'aerial',
    last_extracted_rowid BIGINT NOT NULL DEFAULT 0,
    fact_extracted_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (agent, thread_id)
);

-- One-Shot Schedules Table
CREATE TABLE IF NOT EXISTS one_shot_schedules (
    id TEXT PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    thread_id TEXT NOT NULL,
    prompt TEXT NOT NULL,
    run_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    effort TEXT NOT NULL DEFAULT 'low',
    silent BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_one_shot_schedules_agent_run_at ON one_shot_schedules(agent, run_at);

-- Cron Schedules Table
CREATE TABLE IF NOT EXISTS cron_schedules (
    id TEXT PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    target_id TEXT NOT NULL,
    title_prefix TEXT NOT NULL DEFAULT '',
    cron_expr TEXT NOT NULL,
    prompt TEXT NOT NULL,
    timezone TEXT NOT NULL DEFAULT 'America/Los_Angeles',
    next_run_at TIMESTAMPTZ NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    effort TEXT NOT NULL DEFAULT 'low',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    silent BOOLEAN NOT NULL DEFAULT FALSE,
    last_completed_at TIMESTAMPTZ,
    watch_state JSONB,
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    max_consecutive_failures INTEGER NOT NULL DEFAULT 3
);

CREATE INDEX IF NOT EXISTS idx_cron_schedules_agent_next_run ON cron_schedules(agent, enabled, next_run_at);
CREATE UNIQUE INDEX IF NOT EXISTS uq_cron_schedules_active_titled ON cron_schedules(agent, target_id, cron_expr, timezone, title_prefix) WHERE enabled = TRUE AND title_prefix <> '';
CREATE UNIQUE INDEX IF NOT EXISTS uq_cron_schedules_active_untitled ON cron_schedules(agent, target_id, cron_expr, timezone, md5(prompt)) WHERE enabled = TRUE AND title_prefix = '';

-- Schedule Runs Table
CREATE TABLE IF NOT EXISTS schedule_runs (
    id TEXT PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    schedule_id TEXT NOT NULL,
    schedule_type TEXT NOT NULL,
    message_id TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL,
    thread_id TEXT NOT NULL,
    title TEXT NOT NULL DEFAULT '',
    prompt TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'enqueued',
    started_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ,
    duration_ms BIGINT DEFAULT 0,
    effort TEXT NOT NULL DEFAULT 'low',
    error TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_schedule_runs_started_at ON schedule_runs(started_at DESC);
CREATE INDEX IF NOT EXISTS idx_schedule_runs_schedule_started ON schedule_runs(schedule_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_schedule_runs_status_started ON schedule_runs(status, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_schedule_runs_message_id ON schedule_runs(message_id);
CREATE INDEX IF NOT EXISTS idx_schedule_runs_agent_schedule_started ON schedule_runs(agent, schedule_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_schedule_runs_agent_status_started ON schedule_runs(agent, status, started_at DESC);

-- Facts Table
CREATE TABLE IF NOT EXISTS facts (
    id BIGSERIAL PRIMARY KEY,
    fact_text TEXT NOT NULL CHECK (btrim(fact_text) <> ''),
    embedding vector(384) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_reinforced_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    reinforce_count INTEGER NOT NULL DEFAULT 1,
    source_agent TEXT NOT NULL DEFAULT 'aerial',
    source_thread_id TEXT NOT NULL DEFAULT '',
    superseded_from_id BIGINT REFERENCES facts(id) ON DELETE SET NULL,
    fts_tokens tsvector GENERATED ALWAYS AS (to_tsvector('simple', fact_text)) STORED
);

CREATE INDEX IF NOT EXISTS idx_facts_activity ON facts (reinforce_count DESC, last_reinforced_at DESC);
CREATE INDEX IF NOT EXISTS idx_facts_embedding_hnsw ON facts USING hnsw (embedding vector_cosine_ops);
CREATE INDEX IF NOT EXISTS idx_facts_fts ON facts USING gin(fts_tokens);

-- Session Summaries Table
CREATE TABLE IF NOT EXISTS session_summaries (
    agent TEXT NOT NULL,
    session_id TEXT NOT NULL,
    engine TEXT NOT NULL DEFAULT '',
    thread_id TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    fts_tokens tsvector GENERATED ALWAYS AS (to_tsvector('simple', summary)) STORED,
    embedding vector(384),
    last_indexed_step INT NOT NULL DEFAULT -1,
    last_mtime TIMESTAMPTZ,
    summary_step_watermark INT NOT NULL DEFAULT -1,
    summary_attempts INT NOT NULL DEFAULT 0,
    is_settled BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (agent, session_id)
);

CREATE INDEX IF NOT EXISTS idx_session_summaries_agent_mtime ON session_summaries(agent, last_mtime);
CREATE INDEX IF NOT EXISTS idx_session_summaries_fts ON session_summaries USING GIN(fts_tokens);
CREATE INDEX IF NOT EXISTS idx_session_summaries_mtime ON session_summaries(last_mtime);
CREATE INDEX IF NOT EXISTS idx_session_summaries_thread ON session_summaries(thread_id);
CREATE INDEX IF NOT EXISTS idx_session_summaries_embedding ON session_summaries USING hnsw (embedding vector_cosine_ops);

-- Transcript Steps Table
CREATE TABLE IF NOT EXISTS transcript_steps (
    agent TEXT NOT NULL,
    session_id TEXT NOT NULL,
    step_index INT NOT NULL,
    step_type TEXT NOT NULL DEFAULT '',
    tool_name TEXT NOT NULL DEFAULT '',
    tool_kind TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL DEFAULT '',
    fts_tokens tsvector GENERATED ALWAYS AS (to_tsvector('simple', LEFT(content, 50000))) STORED,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (agent, session_id, step_index),
    FOREIGN KEY (agent, session_id) REFERENCES session_summaries(agent, session_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_transcript_steps_fts ON transcript_steps USING GIN(fts_tokens);
CREATE INDEX IF NOT EXISTS idx_transcript_steps_tool ON transcript_steps(tool_name);
CREATE INDEX IF NOT EXISTS idx_transcript_steps_tool_kind ON transcript_steps(tool_kind);
CREATE INDEX IF NOT EXISTS idx_transcript_steps_agent_created_at ON transcript_steps(agent, created_at DESC);

-- Production Code Coverage Table
CREATE TABLE IF NOT EXISTS production_code_coverage (
    service TEXT NOT NULL,
    file TEXT NOT NULL,
    function_name TEXT NOT NULL,
    coverage_percent REAL NOT NULL DEFAULT 0.0,
    last_executed_at TIMESTAMPTZ,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (service, file, function_name)
);

CREATE INDEX IF NOT EXISTS idx_production_coverage_last_executed ON production_code_coverage(last_executed_at);
CREATE INDEX IF NOT EXISTS idx_production_coverage_service ON production_code_coverage(service);

-- Vanadis Builds Table
CREATE TABLE IF NOT EXISTS vanadis_builds (
    id TEXT PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    thread_id TEXT NOT NULL,
    original_thread_id TEXT NOT NULL DEFAULT '',
    tier INTEGER NOT NULL DEFAULT 2,
    title TEXT NOT NULL DEFAULT '',
    objective TEXT NOT NULL,
    shared_context TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'running',
    status_message_id TEXT NOT NULL DEFAULT '',
    card_key TEXT NOT NULL DEFAULT '',
    prep_steps JSONB NOT NULL DEFAULT '[]'::jsonb,
    quiet BOOLEAN NOT NULL DEFAULT FALSE,
    suppress_completion_wake BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_vanadis_builds_status ON vanadis_builds (status);
CREATE INDEX IF NOT EXISTS idx_vanadis_builds_thread_id ON vanadis_builds (thread_id);
CREATE INDEX IF NOT EXISTS idx_vanadis_builds_agent_status ON vanadis_builds(agent, status);

-- Vanadis Chunks Table
CREATE TABLE IF NOT EXISTS vanadis_chunks (
    id TEXT PRIMARY KEY,
    build_id TEXT NOT NULL REFERENCES vanadis_builds(id) ON DELETE CASCADE,
    chunk_index INTEGER NOT NULL,
    mode TEXT NOT NULL DEFAULT 'pr',
    repo TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL,
    instructions TEXT NOT NULL,
    target_files TEXT[] NOT NULL DEFAULT '{}',
    target_symbols TEXT[] NOT NULL DEFAULT '{}',
    effort TEXT NOT NULL DEFAULT 'low',
    acceptance_criteria TEXT[] NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'pending',
    pr_number INTEGER,
    stall_nudges INTEGER NOT NULL DEFAULT 0,
    depends_on TEXT[] NOT NULL DEFAULT '{}',
    ci_fail_count INTEGER NOT NULL DEFAULT 0,
    ci_checks JSONB NOT NULL DEFAULT '{}'::jsonb,
    rollout_state JSONB NOT NULL DEFAULT '{}'::jsonb,
    banner TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_vanadis_chunks_build_index UNIQUE (build_id, chunk_index),
    CONSTRAINT vanadis_chunks_mode_check CHECK ((mode = 'pr' AND repo <> '') OR (mode = 'action' AND ((repo = '' AND pr_number IS NULL) OR (repo <> '' AND pr_number IS NOT NULL))))
);

CREATE INDEX IF NOT EXISTS idx_vanadis_chunks_build_status ON vanadis_chunks (build_id, status);
CREATE INDEX IF NOT EXISTS idx_vanadis_chunks_repo_pr ON vanadis_chunks (repo, pr_number) WHERE pr_number IS NOT NULL;

-- Procedural Skill Candidates Staging Table
CREATE TABLE IF NOT EXISTS procedural_candidates (
    id BIGSERIAL PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    thread_id TEXT NOT NULL DEFAULT '',
    domain TEXT NOT NULL DEFAULT 'discord',
    loaded_skill TEXT NOT NULL DEFAULT '',
    trigger_pattern TEXT NOT NULL CHECK (btrim(trigger_pattern) <> ''),
    steps_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    avoid_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    embedding vector(384) NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    pr_number INTEGER,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_procedural_candidates_status ON procedural_candidates (status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_procedural_candidates_loaded_skill ON procedural_candidates (status, loaded_skill);
CREATE INDEX IF NOT EXISTS idx_procedural_candidates_agent_thread ON procedural_candidates(agent, thread_id);


-- Event Triggers Table
CREATE TABLE IF NOT EXISTS event_triggers (
    id TEXT PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    channel_id TEXT NOT NULL,
    source TEXT NOT NULL,
    target TEXT NOT NULL,
    event_type TEXT NOT NULL,
    matchers JSONB NOT NULL DEFAULT '[]'::jsonb,
    prompt TEXT NOT NULL,
    effort TEXT NOT NULL DEFAULT 'medium',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    persistent BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ,
    silent BOOLEAN NOT NULL DEFAULT FALSE,
    tool_profile TEXT NOT NULL DEFAULT '',
    watch_state JSONB
);

CREATE INDEX IF NOT EXISTS idx_event_triggers_agent_lookup ON event_triggers (agent, source, target, event_type);
CREATE INDEX IF NOT EXISTS idx_event_triggers_agent_channel ON event_triggers (agent, channel_id, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_event_triggers_matchers ON event_triggers USING GIN (matchers jsonb_path_ops);

-- Prospera Voice Subsystem Tables (owned exclusively by services/prospera)
CREATE TABLE IF NOT EXISTS voice_calls (
    call_id TEXT PRIMARY KEY,
    provider_call_sid TEXT UNIQUE,
    direction TEXT NOT NULL CHECK (direction IN ('outbound', 'inbound')),
    state TEXT NOT NULL,
    end_reason TEXT,
    from_number TEXT NOT NULL CHECK (from_number ~ '^\+[1-9][0-9]{1,14}$'),
    to_number TEXT NOT NULL CHECK (to_number ~ '^\+[1-9][0-9]{1,14}$'),
    callback_of_call_id TEXT REFERENCES voice_calls(call_id) ON DELETE SET NULL,
    discord_channel_id TEXT,
    discord_thread_id TEXT,
    brief JSONB NOT NULL DEFAULT '{}'::jsonb,
    owner_instructions JSONB NOT NULL DEFAULT '[]'::jsonb,
    transcript JSONB NOT NULL DEFAULT '[]'::jsonb,
    live_transcript_cursor INTEGER NOT NULL DEFAULT 0,
    answered_by TEXT,
    voicemail_recording_url TEXT,
    report_status TEXT NOT NULL DEFAULT 'pending' CHECK (report_status IN ('pending', 'awaiting_recording', 'processing', 'delivered', 'failed')),
    report_summary TEXT,
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    answered_at TIMESTAMPTZ,
    ended_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_voice_calls_to_started
    ON voice_calls (to_number, started_at DESC)
    WHERE direction = 'outbound';

CREATE INDEX IF NOT EXISTS idx_voice_calls_state
    ON voice_calls (state)
    WHERE ended_at IS NULL;

CREATE TABLE IF NOT EXISTS voice_messages (
    message_sid TEXT PRIMARY KEY,
    direction TEXT NOT NULL CHECK (direction IN ('outbound', 'inbound')),
    from_number TEXT NOT NULL CHECK (from_number ~ '^\+[1-9][0-9]{1,14}$'),
    to_number TEXT NOT NULL CHECK (to_number ~ '^\+[1-9][0-9]{1,14}$'),
    body TEXT NOT NULL,
    media_urls JSONB NOT NULL DEFAULT '[]'::jsonb,
    related_call_id TEXT REFERENCES voice_calls(call_id) ON DELETE SET NULL,
    discord_delivered BOOLEAN NOT NULL DEFAULT FALSE,
    delivery_status TEXT NOT NULL DEFAULT '',
    error_code TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_voice_messages_created
    ON voice_messages (created_at DESC);

-- Unified Discord Cards Tables (owned exclusively by services/eri)
CREATE TABLE IF NOT EXISTS discord_cards (
    card_key TEXT PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    channel_id TEXT NOT NULL,
    message_id TEXT NOT NULL DEFAULT '',
    header TEXT NOT NULL DEFAULT '',
    banner TEXT NOT NULL DEFAULT '',
    accent_color INTEGER NOT NULL DEFAULT 0,
    sink_requested_seq BIGINT NOT NULL DEFAULT 0,
    sink_applied_seq BIGINT NOT NULL DEFAULT 0,
    render_requested_seq BIGINT NOT NULL DEFAULT 0,
    render_applied_seq BIGINT NOT NULL DEFAULT 0,
    owner_source TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_discord_cards_agent_channel ON discord_cards (agent, channel_id);
CREATE INDEX IF NOT EXISTS idx_discord_cards_pending_render ON discord_cards (agent, updated_at) WHERE render_requested_seq > render_applied_seq;

CREATE TABLE IF NOT EXISTS discord_card_steps (
    card_key TEXT NOT NULL REFERENCES discord_cards(card_key) ON DELETE CASCADE,
    step_key TEXT NOT NULL,
    position INTEGER NOT NULL DEFAULT 0,
    stage TEXT NOT NULL DEFAULT 'pending',
    badge TEXT NOT NULL DEFAULT '',
    tag TEXT NOT NULL DEFAULT '',
    label TEXT NOT NULL DEFAULT '',
    prose_line TEXT NOT NULL DEFAULT '',
    tool_line TEXT NOT NULL DEFAULT '',
    link_label TEXT NOT NULL DEFAULT '',
    link_url TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (card_key, step_key)
);

CREATE INDEX IF NOT EXISTS idx_discord_card_steps_card_pos ON discord_card_steps (card_key, position, step_key);

-- Action Approval Queue Table (owned exclusively by services/eri and services/eri-restate)
CREATE TABLE IF NOT EXISTS approvals (
    id TEXT PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    channel_id TEXT NOT NULL,
    message_id TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    options_json JSONB NOT NULL,
    output_mode TEXT NOT NULL DEFAULT 'none',
    status TEXT NOT NULL DEFAULT 'pending',
    generation INTEGER NOT NULL DEFAULT 1,
    ttl_seconds INTEGER NOT NULL DEFAULT 0,
    expires_at TIMESTAMPTZ,
    chosen_option_id TEXT NOT NULL DEFAULT '',
    chosen_label TEXT NOT NULL DEFAULT '',
    decided_by TEXT NOT NULL DEFAULT '',
    decided_at TIMESTAMPTZ,
    scheduled_for TIMESTAMPTZ,
    results_json JSONB,
    error_message TEXT NOT NULL DEFAULT '',
    turn_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_approvals_agent_status_created_at ON approvals (agent, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_approvals_agent_channel_created_at ON approvals (agent, channel_id, created_at DESC);

-- OAuth2 MCP Broker Tables (owned exclusively by services/egress-proxy)
CREATE TABLE IF NOT EXISTS oauth_connections (
    provider TEXT NOT NULL,
    account TEXT NOT NULL DEFAULT 'default',
    access_token_enc BYTEA NOT NULL,
    refresh_token_enc BYTEA,
    token_type TEXT NOT NULL DEFAULT 'Bearer',
    scope TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ,
    status TEXT NOT NULL DEFAULT 'active',
    last_error TEXT NOT NULL DEFAULT '',
    alerted_at TIMESTAMPTZ,
    last_refreshed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider, account)
);

CREATE TABLE IF NOT EXISTS oauth_pkce_states (
    state TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    account TEXT NOT NULL DEFAULT 'default',
    code_verifier_enc BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_oauth_pkce_states_expires_at ON oauth_pkce_states (expires_at);

-- Entity Graph & Proactive Preferences Tables (coven & haro)
CREATE TABLE IF NOT EXISTS entities (
    id BIGSERIAL PRIMARY KEY,
    canonical_name TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'person',
    summary TEXT NOT NULL DEFAULT '',
    source_agent TEXT NOT NULL DEFAULT '',
    closeness_score DOUBLE PRECISION NOT NULL DEFAULT 0.0,
    last_mentioned_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_entities_canonical_name_lower ON entities (LOWER(canonical_name));
CREATE INDEX IF NOT EXISTS idx_entities_closeness ON entities (closeness_score DESC, last_mentioned_at DESC);

CREATE TABLE IF NOT EXISTS entity_aliases (
    id BIGSERIAL PRIMARY KEY,
    entity_id BIGINT NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
    alias TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_entity_aliases_alias_lower ON entity_aliases (LOWER(alias));
CREATE INDEX IF NOT EXISTS idx_entity_aliases_entity_id ON entity_aliases (entity_id);

CREATE TABLE IF NOT EXISTS entity_edges (
    id BIGSERIAL PRIMARY KEY,
    source_entity_id BIGINT NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
    target_entity_id BIGINT NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
    relation TEXT NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_entity_edges_unique ON entity_edges (source_entity_id, target_entity_id, LOWER(relation));

CREATE TABLE IF NOT EXISTS entity_facts (
    id BIGSERIAL PRIMARY KEY,
    entity_id BIGINT NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
    fact_id BIGINT REFERENCES facts(id) ON DELETE SET NULL,
    fact_text TEXT NOT NULL,
    embedding vector(384),
    fts_tokens tsvector GENERATED ALWAYS AS (to_tsvector('simple', fact_text)) STORED,
    source_thread_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_entity_facts_entity_id ON entity_facts (entity_id);
CREATE INDEX IF NOT EXISTS idx_entity_facts_embedding_hnsw ON entity_facts USING hnsw (embedding vector_cosine_ops) WHERE embedding IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_entity_facts_fts ON entity_facts USING gin(fts_tokens);

CREATE TABLE IF NOT EXISTS proactive_preferences (
    id BIGSERIAL PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    scope TEXT NOT NULL DEFAULT 'global',
    rule_text TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT 'user_explicit' CHECK (source IN ('user_explicit', 'dream_inferred')),
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_proactive_preferences_agent_active_scope ON proactive_preferences (agent, active, scope);

-- Self-Improvement & Curated Ideas Tables (coven)
CREATE TABLE IF NOT EXISTS alignment_repairs (
    id BIGSERIAL PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    summary TEXT NOT NULL,
    source_thread_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_alignment_repairs_agent_status_created_at ON alignment_repairs (agent, status, created_at DESC);

CREATE TABLE IF NOT EXISTS alignment_synthesis (
    agent TEXT PRIMARY KEY,
    synthesis_text TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS skill_calibration_records (
    id BIGSERIAL PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    skill_name TEXT NOT NULL,
    pr_number INT NOT NULL DEFAULT 0,
    action TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'monitoring' CHECK (status IN ('monitoring', 'healthy', 'retired')),
    activation_count INT NOT NULL DEFAULT 0,
    friction_count INT NOT NULL DEFAULT 0,
    audit_pr_number INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    audited_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_skill_calibration_records_agent_status_created_at ON skill_calibration_records (agent, status, created_at);

CREATE TABLE IF NOT EXISTS curated_ideas (
    id BIGSERIAL PRIMARY KEY,
    agent TEXT NOT NULL DEFAULT 'aerial',
    title TEXT NOT NULL,
    summary TEXT NOT NULL,
    rationale TEXT NOT NULL DEFAULT '',
    feasibility_score DOUBLE PRECISION NOT NULL DEFAULT 0,
    fit_score DOUBLE PRECISION NOT NULL DEFAULT 0,
    novelty_score DOUBLE PRECISION NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'accepted', 'dismissed', 'expired')),
    dedup_hash TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_curated_ideas_agent_dedup_hash ON curated_ideas (agent, dedup_hash);
CREATE INDEX IF NOT EXISTS idx_curated_ideas_agent_status_expires_at ON curated_ideas (agent, status, expires_at);




