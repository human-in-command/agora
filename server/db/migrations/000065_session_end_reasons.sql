-- Widen sessions.end_reason to the closed list of seven written reasons plus
-- the two legacy values (detached, restarted), and backfill end_reason on any
-- in-flight odea/session.terminate actions so no open stop lacks its reason.
-- Existing session rows are never rewritten or guessed.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE sessions
    DROP CONSTRAINT IF EXISTS sessions_end_reason_check;

ALTER TABLE sessions
    ADD CONSTRAINT sessions_end_reason_check
    CHECK (end_reason IS NULL OR end_reason IN (
        'stop_requested',
        'handoff',
        'hibernated',
        'session_left',
        'failed',
        'expired',
        'token_revoked',
        'detached',
        'restarted'
    ));

UPDATE actions
   SET parameters = COALESCE(parameters, '{}'::jsonb) || jsonb_build_object(
           'end_reason',
           CASE
               WHEN parameters IS NOT NULL
                AND parameters->>'handoff_id' IS NOT NULL
                AND parameters->>'handoff_id' <> ''
                AND parameters->>'handoff_id' <> '0'
               THEN 'handoff'
               ELSE 'stop_requested'
           END
       )
 WHERE type = 'odea/session.terminate'
   AND state IN ('requested', 'in_progress')
   AND (parameters IS NULL OR NOT (parameters ? 'end_reason'));
