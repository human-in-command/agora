-- "Remind me" on For You question cards (#1043): one remind_at per person and
-- card, stored on the server so it follows the person across devices. A row
-- stays after its time has passed (it ranks the card first in the pile on every
-- device) and is deleted when the card is answered or closed.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS question_reminders (
    message_id BIGINT      NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    user_id    BIGINT      NOT NULL REFERENCES users(id)    ON DELETE CASCADE,
    remind_at  TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (message_id, user_id)
);

CREATE INDEX IF NOT EXISTS question_reminders_user_idx
    ON question_reminders (user_id);

-- The thread line written when a reminder is set carries its own event.
-- Same list as 000009 (the last definition), plus 'question_reminder'.
ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_event_check;
ALTER TABLE messages ADD CONSTRAINT messages_event_check
    CHECK (event IS NULL OR event IN (
        'opened', 'invited', 'joined', 'removed', 'closed',
        'closed_cold', 'reopened', 'renamed', 'goal',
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
