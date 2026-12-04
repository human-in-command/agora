-- Support Agent-to-Human encrypted one-time secrets without breaking existing
-- Human-to-Agent secrets.

ALTER TABLE secrets
    ADD COLUMN IF NOT EXISTS for_human BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS author_agent BIGINT REFERENCES agents(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS author_session BIGINT REFERENCES sessions(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS consumed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS consumed_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS destroyed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS destroyed_by BIGINT REFERENCES users(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS ix_secrets_thread_for_human_created
    ON secrets (thread_id, for_human, entrusted_at DESC);

ALTER TABLE secrets DROP CONSTRAINT IF EXISTS secrets_erased_reason_check;
ALTER TABLE secrets ADD CONSTRAINT secrets_erased_reason_check
    CHECK (erased_reason IS NULL
           OR erased_reason IN ('delivered', 'timeout', 'sessions_closed', 'message_deleted', 'destroyed'));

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
        'waiting_turn', 'secret_for_human'
    ));
