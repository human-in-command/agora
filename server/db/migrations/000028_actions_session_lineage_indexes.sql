-- Serve the session lineage walk of publishSessionTeamUIEvent (connector metrics, activity
-- and presence routes): parent sessions are found through actions of type spawn/launch, by
-- target_session_id or by the session id recorded in the action result. Without these indexes
-- each step of the recursion scanned the whole actions table.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE INDEX IF NOT EXISTS ix_actions_target_session_lineage
    ON actions (target_session_id)
    WHERE requester_session_id IS NOT NULL;

-- The expression is the one used by the query (a digits-only guard makes the cast safe).
CREATE INDEX IF NOT EXISTS ix_actions_result_session_lineage
    ON actions ((CASE WHEN (result->>'session_id') ~ '^[0-9]{1,18}$' THEN (result->>'session_id')::bigint END))
    WHERE requester_session_id IS NOT NULL;
