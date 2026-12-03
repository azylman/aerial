CREATE TABLE IF NOT EXISTS monitors (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    target_url TEXT NOT NULL,
    interval_seconds INTEGER NOT NULL CHECK (interval_seconds > 0),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    last_status INTEGER,
    last_checked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS check_runs (
    id UUID PRIMARY KEY,
    monitor_id UUID NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    status_code INTEGER NOT NULL,
    latency_ms BIGINT NOT NULL,
    error_text TEXT NOT NULL DEFAULT '',
    checked_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_check_runs_monitor_checked_at
    ON check_runs (monitor_id, checked_at DESC);
