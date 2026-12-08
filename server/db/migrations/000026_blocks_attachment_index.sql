-- Serve the per-attachment deck lookup of GET /api/v3/threads/{id}/messages
-- (blocks WHERE thread_id = ? AND attachment_id = ? ORDER BY id LIMIT 1), which
-- had no matching index and scanned the blocks of the thread once per attachment.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE INDEX IF NOT EXISTS ix_blocks_thread_attachment
    ON blocks (thread_id, attachment_id, id)
    WHERE attachment_id IS NOT NULL;
