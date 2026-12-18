-- Automatic close of an open thread whose agents are all gone (#1059): the
-- thread carries its own close reason, and the system line its own event,
-- distinct from the cold close.
-- Additive migration (two CHECK lists widened): single-transaction safe,
-- idempotent, no CONCURRENTLY.

ALTER TABLE threads DROP CONSTRAINT IF EXISTS threads_closed_reason_check;
ALTER TABLE threads ADD CONSTRAINT threads_closed_reason_check
    CHECK (closed_reason IS NULL OR closed_reason IN ('voluntary', 'cold', 'operator', 'no_agent'));

-- Same list as 000060 (the last definition), plus 'closed_no_agent'.
ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_event_check;
ALTER TABLE messages ADD CONSTRAINT messages_event_check
    CHECK (event IS NULL OR event IN (
        'opened', 'invited', 'joined', 'removed', 'closed',
        'closed_cold', 'closed_no_agent', 'reopened', 'renamed', 'goal',
        'step_added', 'step_status', 'step_removed', 'mandate',
        'document', 'launch', 'launch_done', 'launch_failed',
        'end_requested', 'end_done', 'end_failed', 'end_warned',
        'effort', 'request_withdrawn', 'question_closed', 'wake',
        'left', 'block_status', 'block_remark', 'document_remark',
        'waiting_turn', 'secret_for_human',
        'invite_pending', 'invite_approved', 'invite_refused',
        'gateway_proposal', 'gateway_proposal_decided',
        'question_reminder'
    ));
