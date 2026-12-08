-- Multi-thread documents (GH #37): allow one live review deck / document to
-- be attached to several threads while keeping decks.thread_id as its origin
-- (master) thread. Additive, idempotent, single-transaction safe.

CREATE TABLE IF NOT EXISTS deck_threads (
    deck_id             BIGINT      NOT NULL REFERENCES decks(id) ON DELETE CASCADE,
    thread_id           BIGINT      NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    is_origin           BOOLEAN     NOT NULL DEFAULT FALSE,
    access_mode         TEXT        NOT NULL DEFAULT 'edit',
    pinned_at           TIMESTAMPTZ,
    pinned_by           TEXT,
    attached_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    attached_by_agent   BIGINT      REFERENCES agents(id),
    attached_by_session BIGINT      REFERENCES sessions(id),
    PRIMARY KEY (deck_id, thread_id),
    CONSTRAINT deck_threads_access_mode_check CHECK (access_mode IN ('edit', 'read'))
);

CREATE INDEX IF NOT EXISTS ix_deck_threads_thread
    ON deck_threads (thread_id, deck_id);

CREATE INDEX IF NOT EXISTS ix_deck_threads_thread_pinned
    ON deck_threads (thread_id, pinned_at DESC)
    WHERE pinned_at IS NOT NULL;

-- Backfill every existing deck with its origin thread row.
INSERT INTO deck_threads (
    deck_id, thread_id, is_origin, access_mode,
    pinned_at, pinned_by, attached_at,
    attached_by_agent, attached_by_session
)
SELECT
    d.id, d.thread_id, TRUE, 'edit',
    d.pinned_at, d.pinned_by, d.created_at,
    d.owner_agent, d.created_session
FROM decks d
ON CONFLICT (deck_id, thread_id) DO NOTHING;

-- Guarantee the invariant at the database level: every newly inserted deck
-- always has its origin row in deck_threads.
CREATE OR REPLACE FUNCTION fn_decks_ensure_origin_deck_thread()
RETURNS TRIGGER AS $$
BEGIN
    INSERT INTO deck_threads (
        deck_id, thread_id, is_origin, access_mode,
        pinned_at, pinned_by, attached_at,
        attached_by_agent, attached_by_session
    )
    VALUES (
        NEW.id, NEW.thread_id, TRUE, 'edit',
        NEW.pinned_at, NEW.pinned_by, COALESCE(NEW.created_at, now()),
        NEW.owner_agent, NEW.created_session
    )
    ON CONFLICT (deck_id, thread_id) DO NOTHING;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_decks_ensure_origin_deck_thread ON decks;
CREATE TRIGGER trg_decks_ensure_origin_deck_thread
    AFTER INSERT ON decks
    FOR EACH ROW
    EXECUTE FUNCTION fn_decks_ensure_origin_deck_thread();
