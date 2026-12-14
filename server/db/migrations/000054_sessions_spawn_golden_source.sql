-- Golden source for session spawn lineage and requested level: a session row
-- records the spawn action that created it and the level that launch asked
-- for, so read paths never re-derive them from action JSONB.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS spawn_action_id BIGINT REFERENCES actions(id) ON DELETE SET NULL;

ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS requested_level TEXT;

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

-- Backfill requested_level from the spawn action parameters: the level slug
-- (or its numeric string) wins, then the integer rank, including the
-- sub-level notches right below a tier, mirroring domain.ParseLevel and
-- domain.LevelOfRank.
UPDATE sessions s
SET requested_level = derived.level
FROM (
    SELECT a.id AS action_id,
           COALESCE(
               CASE WHEN jsonb_typeof(a.parameters->'level') = 'string' THEN
                   CASE lower(regexp_replace(a.parameters->>'level', '^\s+|\s+$', '', 'g'))
                       WHEN 'basic' THEN 'basic' WHEN '10' THEN 'basic'
                       WHEN 'standard' THEN 'standard' WHEN '20' THEN 'standard'
                       WHEN 'advanced' THEN 'advanced' WHEN '30' THEN 'advanced'
                       WHEN 'expert' THEN 'expert' WHEN '40' THEN 'expert'
                       WHEN 'max' THEN 'max' WHEN '50' THEN 'max'
                   END
               END,
               CASE WHEN jsonb_typeof(a.parameters->'rank') = 'number'
                         AND a.parameters->>'rank' ~ '^[0-9]{1,9}$' THEN
                   CASE (a.parameters->>'rank')::int
                       WHEN 9 THEN 'basic' WHEN 10 THEN 'basic'
                       WHEN 19 THEN 'standard' WHEN 20 THEN 'standard'
                       WHEN 29 THEN 'advanced' WHEN 30 THEN 'advanced'
                       WHEN 39 THEN 'expert' WHEN 40 THEN 'expert'
                       WHEN 49 THEN 'max' WHEN 50 THEN 'max'
                   END
               END
           ) AS level
    FROM actions a
    WHERE a.type IN ('agora/host.session.spawn', 'launch', 'spawn')
) derived
WHERE s.spawn_action_id = derived.action_id
  AND s.requested_level IS NULL
  AND derived.level IS NOT NULL;
