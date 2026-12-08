-- Persist conduct reminders, follow-ups, and guardrail refusals for platform
-- admin measurement (no message content, thread subjects, or goal text).
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS conduct_events (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    rule          TEXT NOT NULL
                  CHECK (length(rule) BETWEEN 1 AND 64),
    outcome       TEXT NOT NULL
                  CHECK (outcome IN ('reminded', 'blocked', 'followed')),
    ref_event_id  BIGINT REFERENCES conduct_events(id) ON DELETE SET NULL,
    agent_id      BIGINT REFERENCES agents(id) ON DELETE SET NULL,
    session_id    BIGINT REFERENCES sessions(id) ON DELETE SET NULL,
    -- Intentionally no FK: unknown-thread refusals and thread lifecycle.
    thread_id     BIGINT,
    owner_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    http_status   INTEGER CHECK (http_status IS NULL OR http_status BETWEEN 400 AND 599),
    meta          JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX IF NOT EXISTS idx_conduct_events_at
    ON conduct_events (at DESC);

CREATE INDEX IF NOT EXISTS idx_conduct_events_rule_at
    ON conduct_events (rule, at DESC);

CREATE INDEX IF NOT EXISTS idx_conduct_events_session_rule_at
    ON conduct_events (session_id, rule, at DESC)
    WHERE session_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_conduct_events_thread_rule_at
    ON conduct_events (thread_id, rule, at DESC)
    WHERE thread_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_conduct_events_agent_rule_at
    ON conduct_events (agent_id, rule, at DESC)
    WHERE agent_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_conduct_events_ref_event_unique
    ON conduct_events (ref_event_id)
    WHERE ref_event_id IS NOT NULL;
