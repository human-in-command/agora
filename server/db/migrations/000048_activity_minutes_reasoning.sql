-- Record the reasoning effort level in force for each minute of session usage (#437).
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.
-- Minutes recorded before this migration keep reasoning IS NULL and fall back
-- to their session's current reasoning level when queried.

ALTER TABLE activity_minutes
    ADD COLUMN IF NOT EXISTS reasoning TEXT;

ALTER TABLE activity_minutes
    DROP CONSTRAINT IF EXISTS activity_minutes_reasoning_check;

ALTER TABLE activity_minutes
    ADD CONSTRAINT activity_minutes_reasoning_check
    CHECK (reasoning IS NULL OR length(reasoning) BETWEEN 1 AND 40);
