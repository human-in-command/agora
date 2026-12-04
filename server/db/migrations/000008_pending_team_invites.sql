-- Pending team agent invitations and per-thread agent grants.
-- Additive migration: single-transaction safe, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS pending_agent_invites (
    id                   BIGSERIAL PRIMARY KEY,
    thread_id            BIGINT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    team_id              BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    target_agent_id      BIGINT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    target_session_id    BIGINT REFERENCES sessions(id) ON DELETE SET NULL,
    owner_user_id        BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    requester_agent_id   BIGINT REFERENCES agents(id) ON DELETE SET NULL,
    requester_session_id BIGINT REFERENCES sessions(id) ON DELETE SET NULL,
    requester_handle     TEXT NOT NULL DEFAULT '',
    reason               TEXT NOT NULL DEFAULT '',
    state                TEXT NOT NULL DEFAULT 'pending'
                         CHECK (state IN ('pending', 'approved_thread', 'approved_team', 'refused', 'cancelled')),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at           TIMESTAMPTZ,
    decided_by           BIGINT REFERENCES users(id) ON DELETE SET NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_pending_agent_invites_open
    ON pending_agent_invites (thread_id, target_agent_id)
    WHERE state = 'pending';

CREATE INDEX IF NOT EXISTS ix_pending_agent_invites_owner
    ON pending_agent_invites (owner_user_id, state)
    WHERE state = 'pending';

CREATE TABLE IF NOT EXISTS thread_agent_grants (
    id         BIGSERIAL PRIMARY KEY,
    thread_id  BIGINT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    agent_id   BIGINT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    granted_by BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    granted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at TIMESTAMPTZ,
    revoked_by BIGINT REFERENCES users(id) ON DELETE SET NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_thread_agent_grants_active
    ON thread_agent_grants (thread_id, agent_id)
    WHERE revoked_at IS NULL;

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
        'invite_pending', 'invite_approved', 'invite_refused'
    ));
