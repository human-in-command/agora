-- Ephemeral task worker mode: structured output contract attached to a session.
-- Additive, idempotent, single-transaction migration: adds nullable
-- sessions.task_contract JSONB.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'sessions'
          AND column_name = 'task_contract'
    ) THEN
        ALTER TABLE sessions
            ADD COLUMN task_contract JSONB;
    END IF;
END
$$;
