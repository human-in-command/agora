-- Guest gateway proposals: an agent session asks for a guest gateway and an
-- operator approves or rejects it. No gateway row (hence no code and no
-- external access) exists until the proposal is approved.
-- Additive migration: single-transaction safe, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS gateway_proposals (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id            BIGINT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL CHECK (length(name) BETWEEN 2 AND 40),
    duration_h           INTEGER NOT NULL CHECK (duration_h > 0),
    include_history      BOOLEAN NOT NULL DEFAULT TRUE,
    requester_agent_id   BIGINT REFERENCES agents(id) ON DELETE SET NULL,
    requester_session_id BIGINT REFERENCES sessions(id) ON DELETE SET NULL,
    requester_handle     TEXT NOT NULL DEFAULT '',
    state                TEXT NOT NULL DEFAULT 'pending'
                         CHECK (state IN ('pending', 'approved', 'rejected')),
    reason               TEXT NOT NULL DEFAULT '',
    gateway_id           BIGINT REFERENCES gateways(id) ON DELETE SET NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at           TIMESTAMPTZ,
    decided_by           BIGINT REFERENCES users(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS ix_gateway_proposals_pending
    ON gateway_proposals (thread_id)
    WHERE state = 'pending';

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
        'gateway_proposal', 'gateway_proposal_decided'
    ));
