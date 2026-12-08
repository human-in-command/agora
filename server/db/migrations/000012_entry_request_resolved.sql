-- A join request stays resolved once its requester has been admitted to the
-- thread, even if the requester leaves later. Resolution is recorded on the
-- request itself and set by a trigger, so every admission path is covered.
-- Additive migration: single-transaction safe, no CONCURRENTLY.

ALTER TABLE entry_requests ADD COLUMN IF NOT EXISTS resolved_at TIMESTAMPTZ;

CREATE OR REPLACE FUNCTION resolve_entry_requests_on_join() RETURNS trigger AS $$
BEGIN
    UPDATE entry_requests er
       SET resolved_at = now()
     WHERE er.thread_id = NEW.thread_id
       AND er.resolved_at IS NULL
       AND ((NEW.session_id IS NOT NULL AND er.session_id = NEW.session_id)
            OR (NEW.session_id IS NULL AND er.agent_id = NEW.agent_id));
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_resolve_entry_requests_on_join ON thread_participants;
CREATE TRIGGER trg_resolve_entry_requests_on_join
    AFTER INSERT ON thread_participants
    FOR EACH ROW EXECUTE FUNCTION resolve_entry_requests_on_join();

-- Backfill: requests whose requester is already a participant.
UPDATE entry_requests er
   SET resolved_at = now()
 WHERE er.resolved_at IS NULL
   AND EXISTS (
       SELECT 1 FROM thread_participants tp
        WHERE tp.thread_id = er.thread_id
          AND ((tp.session_id IS NOT NULL AND tp.session_id = er.session_id)
               OR (tp.session_id IS NULL AND tp.agent_id = er.agent_id)));
