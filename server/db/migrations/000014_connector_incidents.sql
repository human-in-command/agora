-- Add connector_incidents table for connector/hook incident telemetry and stuck-session alerts.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS connector_incidents (
    id BIGSERIAL PRIMARY KEY,
    kind TEXT NOT NULL,
    severity TEXT NOT NULL DEFAULT 'warning',
    machine TEXT NOT NULL DEFAULT '',
    agent TEXT NOT NULL DEFAULT '',
    session_code TEXT NOT NULL DEFAULT '',
    tool TEXT NOT NULL DEFAULT '',
    message TEXT NOT NULL,
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_connector_incidents_created_at
    ON connector_incidents (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_connector_incidents_session_kind_created_at
    ON connector_incidents (session_code, kind, created_at DESC);
