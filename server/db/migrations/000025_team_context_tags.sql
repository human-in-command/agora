-- Explicit work / personal context tags on teams.
-- Additive migration: single-transaction safe, idempotent, no concurrent index builds.
-- An empty array means "untagged"; both tags together mean "shared".

ALTER TABLE teams
    ADD COLUMN IF NOT EXISTS context_tags TEXT[] NOT NULL DEFAULT '{}';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'teams_context_tags_check'
          AND conrelid = 'teams'::regclass
    ) THEN
        ALTER TABLE teams
            ADD CONSTRAINT teams_context_tags_check
            CHECK (context_tags <@ ARRAY['work', 'personal']::text[]);
    END IF;
END
$$;
