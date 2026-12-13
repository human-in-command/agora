-- Global per-owner switch to pause automatic wake-ups without cancelling them.
-- Additive, idempotent, single-transaction migration: adds users.wakeups_paused
-- defaulting to FALSE.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'users'
          AND column_name = 'wakeups_paused'
    ) THEN
        ALTER TABLE users
            ADD COLUMN wakeups_paused BOOLEAN NOT NULL DEFAULT FALSE;
    END IF;
END
$$;
