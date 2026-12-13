-- Configurable warm hibernation on idle sessions with atomic on-demand wake.
-- Additive, idempotent, single-transaction migration:
--   1. Adds warm hibernation operator settings on users.
--   2. Extends handoffs.state with 'hibernated' and handoffs.trigger_kind with 'hibernate'.
--   3. Adds a partial index for fast lookup of hibernated handoffs.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'users'
          AND column_name = 'warm_hibernate_enabled'
    ) THEN
        ALTER TABLE users
            ADD COLUMN warm_hibernate_enabled BOOLEAN NOT NULL DEFAULT FALSE;
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'users'
          AND column_name = 'warm_hibernate_idle_minutes'
    ) THEN
        ALTER TABLE users
            ADD COLUMN warm_hibernate_idle_minutes INTEGER NOT NULL DEFAULT 45
            CHECK (warm_hibernate_idle_minutes BETWEEN 10 AND 240);
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'users'
          AND column_name = 'warm_hibernate_context_min'
    ) THEN
        ALTER TABLE users
            ADD COLUMN warm_hibernate_context_min INTEGER NOT NULL DEFAULT 50000
            CHECK (warm_hibernate_context_min BETWEEN 10000 AND 500000);
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'users'
          AND column_name = 'warm_hibernate_fallback_requests'
    ) THEN
        ALTER TABLE users
            ADD COLUMN warm_hibernate_fallback_requests INTEGER
            CHECK (warm_hibernate_fallback_requests IS NULL OR warm_hibernate_fallback_requests >= 1);
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'users'
          AND column_name = 'warm_hibernate_fallback_tokens'
    ) THEN
        ALTER TABLE users
            ADD COLUMN warm_hibernate_fallback_tokens BIGINT
            CHECK (warm_hibernate_fallback_tokens IS NULL OR warm_hibernate_fallback_tokens >= 1);
    END IF;
END
$$;

ALTER TABLE handoffs
    DROP CONSTRAINT IF EXISTS handoffs_state_check;
ALTER TABLE handoffs
    ADD CONSTRAINT handoffs_state_check
    CHECK (state IN ('handoff_note', 'launch', 'hibernated', 'done', 'abandoned'));

ALTER TABLE handoffs
    DROP CONSTRAINT IF EXISTS handoffs_trigger_kind_check;
ALTER TABLE handoffs
    ADD CONSTRAINT handoffs_trigger_kind_check
    CHECK (trigger_kind IN ('manual', 'auto', 'hibernate'));

CREATE INDEX IF NOT EXISTS ix_handoffs_hibernated
    ON handoffs (session_id)
    WHERE state = 'hibernated';
