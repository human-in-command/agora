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
