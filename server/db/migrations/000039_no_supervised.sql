-- "No supervised subscription" (#218): a project set so never runs on a subscription a
-- company supervises. It replaces the rule that read the personal tag: the projects that
-- are only personal start with it on, so none loses its protection. They are set when the
-- column appears, and never again: the owner decides afterwards.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'repositories'
          AND column_name = 'no_supervised'
    ) THEN
        ALTER TABLE repositories
            ADD COLUMN no_supervised BOOLEAN NOT NULL DEFAULT FALSE;
        UPDATE repositories
        SET no_supervised = TRUE
        WHERE 'personal' = ANY(context_tags) AND NOT 'work' = ANY(context_tags);
    END IF;
END
$$;
