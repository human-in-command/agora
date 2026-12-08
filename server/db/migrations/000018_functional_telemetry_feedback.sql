-- Add agent_feedback and arbitration_audit_log tables for functional telemetry
-- and the agent feedback loop.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS agent_feedback (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT,
    session_id BIGINT NULL,
    actor_handle TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL CHECK (category IN ('bug', 'friction', 'missing', 'ux', 'other')),
    title TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT '',
    command TEXT NOT NULL DEFAULT '',
    thread_id BIGINT NULL,
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'triaged', 'resolved', 'wontfix')),
    triage_note TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_feedback_status_created_at
    ON agent_feedback (status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_feedback_owner_created_at
    ON agent_feedback (owner_user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS arbitration_audit_log (
    id BIGSERIAL PRIMARY KEY,
    owner_user_id BIGINT NOT NULL,
    kind TEXT NOT NULL,
    requested_level TEXT NOT NULL DEFAULT '',
    chosen_tool TEXT NOT NULL DEFAULT '',
    chosen_model TEXT NOT NULL DEFAULT '',
    account_provider TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    quota_snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_arbitration_audit_log_owner_created_at
    ON arbitration_audit_log (owner_user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_arbitration_audit_log_kind_created_at
    ON arbitration_audit_log (kind, created_at DESC);
