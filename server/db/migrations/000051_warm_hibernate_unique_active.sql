-- Extend ux_handoffs_active_session to cover 'hibernated' handoffs so a
-- session cannot hold a hibernated handoff alongside another active handoff
-- ('handoff_note' or 'launch').
-- Additive, idempotent, single-transaction migration.

DROP INDEX IF EXISTS ux_handoffs_active_session;
CREATE UNIQUE INDEX ux_handoffs_active_session
    ON handoffs (session_id)
    WHERE state IN ('handoff_note', 'launch', 'hibernated');
