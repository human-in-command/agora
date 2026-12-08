-- Additive indexes for overview and recent activity endpoints.

CREATE INDEX IF NOT EXISTS ix_thread_receipts_received_at
    ON thread_receipts (received_at DESC);

CREATE INDEX IF NOT EXISTS ix_messages_overview_window
    ON messages (created_at DESC, thread_id)
    WHERE deleted_at IS NULL AND archived_at IS NULL AND kind <> 'system';

CREATE INDEX IF NOT EXISTS ix_messages_thread_created
    ON messages (thread_id, created_at DESC)
    WHERE deleted_at IS NULL AND archived_at IS NULL AND kind <> 'system';

CREATE INDEX IF NOT EXISTS ix_messages_author_created
    ON messages (author_agent, created_at DESC)
    WHERE author_agent IS NOT NULL AND deleted_at IS NULL AND kind <> 'system';
