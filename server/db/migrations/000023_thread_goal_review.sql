-- Single source of truth for thread goal freshness: when the current goal was
-- last set or confirmed, and by whom (agent or human handle).
-- Additive migration: single-transaction safe and idempotent.

ALTER TABLE threads
    ADD COLUMN IF NOT EXISTS goal_reviewed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS goal_reviewed_by TEXT
        CHECK (goal_reviewed_by IS NULL OR length(goal_reviewed_by) <= 120);

-- Backfill threads that already carry a goal and have no review timestamp yet:
-- use the latest non-deleted 'goal' system event when present, otherwise fall
-- back to the thread's creation timestamp and creator handle.
WITH latest_goal AS (
    SELECT DISTINCT ON (m.thread_id)
           m.thread_id,
           m.created_at,
           COALESCE(
               NULLIF(BTRIM(m.event_data->>'qui'), ''),
               NULLIF(BTRIM(m.event_data->>'who'), ''),
               CASE
                   WHEN ca.id IS NULL THEN NULL
                   WHEN ca.agent_type IN ('human', 'humain') THEN ca.name || '@agora'
                   WHEN cm.name IS NOT NULL AND cm.name <> '' THEN ca.name || '@' || cm.name
                   ELSE ca.name
               END
           ) AS reviewer
    FROM messages m
    LEFT JOIN agents ca ON ca.id = m.caused_by_agent
    LEFT JOIN machines cm ON cm.id = ca.machine_id
    WHERE m.kind = 'system'
      AND m.event = 'goal'
      AND m.deleted_at IS NULL
    ORDER BY m.thread_id, m.id DESC
),
creator_handle AS (
    SELECT t.id AS thread_id,
           CASE
               WHEN a.id IS NULL THEN NULL
               WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora'
               WHEN m.name IS NOT NULL AND m.name <> '' THEN a.name || '@' || m.name
               ELSE a.name
           END AS handle
    FROM threads t
    LEFT JOIN agents a ON a.id = t.created_by
    LEFT JOIN machines m ON m.id = a.machine_id
)
UPDATE threads t
SET goal_reviewed_at = COALESCE(lg.created_at, t.created_at),
    goal_reviewed_by = COALESCE(
        t.goal_reviewed_by,
        LEFT(COALESCE(lg.reviewer, ch.handle), 120)
    )
FROM creator_handle ch
LEFT JOIN latest_goal lg ON lg.thread_id = ch.thread_id
WHERE t.id = ch.thread_id
  AND t.goal IS NOT NULL
  AND BTRIM(t.goal) <> ''
  AND t.goal_reviewed_at IS NULL;
