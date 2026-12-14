-- Golden source for session spawn lineage: a session row points directly to
-- the spawn action that created it, so read paths join through spawn_action_id
-- instead of scanning actions.result JSONB.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS spawn_action_id BIGINT REFERENCES actions(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_sessions_spawn_action_id
    ON sessions (spawn_action_id)
    WHERE spawn_action_id IS NOT NULL;

-- Backfill spawn_action_id from the latest spawn action that targeted the
-- session (by target_session_id, or by the session id recorded in result).
UPDATE sessions s
SET spawn_action_id = latest.action_id
FROM (
    SELECT DISTINCT ON (m.session_id) m.session_id, m.id AS action_id
    FROM (
        SELECT a.id,
               COALESCE(a.target_session_id,
                        CASE WHEN a.result->>'session_id' ~ '^[0-9]{1,18}$'
                             THEN (a.result->>'session_id')::bigint END) AS session_id
        FROM actions a
        WHERE a.type IN ('agora/host.session.spawn', 'launch', 'spawn')
          AND (a.target_session_id IS NOT NULL
               OR a.result->>'session_id' ~ '^[0-9]{1,18}$')
    ) m
    WHERE m.session_id IS NOT NULL
    ORDER BY m.session_id, m.id DESC
) latest
WHERE s.id = latest.session_id
  AND s.spawn_action_id IS NULL;
