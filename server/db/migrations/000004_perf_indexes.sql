-- Performance indexes for hot overview, activity, and session endpoints.

CREATE INDEX IF NOT EXISTS ix_messages_author_session_created
    ON messages (author_session, created_at DESC)
    WHERE author_session IS NOT NULL AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS ix_messages_created_at
    ON messages (created_at DESC)
    WHERE deleted_at IS NULL;
