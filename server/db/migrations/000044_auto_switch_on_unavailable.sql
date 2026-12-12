-- Rename automatic failover setting from quota-only to subscription unavailability
-- (exhausted credit, human suspension, or repeated launch failures).
-- Additive, idempotent, single-transaction migration: adds auto_switch_on_unavailable
-- and copies the existing value of auto_switch_on_quota once on upgrade.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'users'
          AND column_name = 'auto_switch_on_unavailable'
    ) THEN
        ALTER TABLE users
            ADD COLUMN auto_switch_on_unavailable BOOLEAN NOT NULL DEFAULT FALSE;
        UPDATE users
            SET auto_switch_on_unavailable = auto_switch_on_quota
            WHERE auto_switch_on_quota = TRUE;
    END IF;
END
$$;
