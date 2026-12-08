-- Add user_level_overrides table for per-user cognitive tier assignments
-- and model enable/disable controls (rank 0 = disabled, 10..50 = tier rank).
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS user_level_overrides (
    owner_user_id BIGINT NOT NULL,
    tool TEXT NOT NULL,
    model_id TEXT NOT NULL,
    rank INT NOT NULL CHECK (rank IN (0, 10, 20, 30, 40, 50)),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (owner_user_id, tool, model_id)
);

CREATE INDEX IF NOT EXISTS idx_user_level_overrides_owner
    ON user_level_overrides (owner_user_id);
