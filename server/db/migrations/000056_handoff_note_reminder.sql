-- Dedicated handoff-note reminder tracking (#858): when a session receives
-- the initial handoff signal inside a mixed lot and ends its turn without
-- depositing its note, Odea sends exactly one autonomous reminder breadcrumb.
--   * note_signal_bc_id: id of the initial signal breadcrumb posted by
--     RequestHandoff (manual, auto, and hibernate triggers alike).
--   * note_signal_acked_at: stamped once, when the connector delivery cursor
--     first reaches that breadcrumb.
--   * note_reminded_at: atomic claim stamp, set at most once when the single
--     reminder is emitted (due_at then receives its one-time grace floor).
-- Also records last_busy_at on the Solo ephemeral presence table so the
-- reminder rule can tell an observed turn end from a never-busy session.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE handoffs
    ADD COLUMN IF NOT EXISTS note_signal_bc_id BIGINT;

ALTER TABLE handoffs
    ADD COLUMN IF NOT EXISTS note_signal_acked_at TIMESTAMPTZ;

ALTER TABLE handoffs
    ADD COLUMN IF NOT EXISTS note_reminded_at TIMESTAMPTZ;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM information_schema.tables
        WHERE table_schema = 'public'
          AND table_name = 'ephemeral_session_presence'
    ) THEN
        ALTER TABLE ephemeral_session_presence
            ADD COLUMN IF NOT EXISTS last_busy_at TIMESTAMPTZ;
    END IF;
END $$;
