-- delivery_blocked gains an author: 'delivery' when the connector's
-- heartbeat wrote it, 'turn' when a failed turn did. Each author clears only
-- its own state: an empty heartbeat never erases a turn failure, and a
-- successful turn never erases a heartbeat blockage.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.
-- Existing blocked rows were written by the heartbeat: backfilled 'delivery'.

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS delivery_blocked_author TEXT
    CHECK (delivery_blocked_author IS NULL OR delivery_blocked_author IN ('delivery', 'turn'));

UPDATE sessions SET delivery_blocked_author = 'delivery'
    WHERE delivery_blocked IS NOT NULL AND delivery_blocked_author IS NULL;
