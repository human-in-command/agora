-- Use of the agora command (#55): totals per day, agent, command, outcome and
-- duration class, as connectors report them in batches. Content-free: never an
-- argument, a message or a session. agent_id 0: no agent recognized; no foreign
-- key, so a total outlives its agent. Kept 90 days (sweeper).
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS command_usage (
    day      DATE NOT NULL,
    agent_id BIGINT NOT NULL DEFAULT 0,
    command  TEXT NOT NULL CHECK (length(command) BETWEEN 1 AND 64),
    outcome  TEXT NOT NULL CHECK (outcome IN ('ok', 'refused', 'error')),
    error    TEXT NOT NULL DEFAULT '' CHECK (length(error) <= 64),
    -- Upper bound of the duration class, in milliseconds.
    le_ms    INTEGER NOT NULL CHECK (le_ms > 0),
    uses     BIGINT NOT NULL CHECK (uses > 0),
    PRIMARY KEY (day, agent_id, command, outcome, error, le_ms)
);
