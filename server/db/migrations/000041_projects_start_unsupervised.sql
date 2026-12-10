-- A project starts closed to supervised subscriptions (#258): they may now be picked by
-- themselves, so work that is not for the company must not reach them unnoticed. Every
-- new project starts so, and so do the existing ones, except those tagged as work only.
-- They are set when the default changes, and never again: the owner decides afterwards.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'repositories'
          AND column_name = 'no_supervised'
          AND column_default IS DISTINCT FROM 'true'
    ) THEN
        ALTER TABLE repositories
            ALTER COLUMN no_supervised SET DEFAULT TRUE;
        UPDATE repositories
        SET no_supervised = TRUE
        WHERE NOT ('work' = ANY(context_tags) AND NOT 'personal' = ANY(context_tags));
    END IF;
END
$$;
