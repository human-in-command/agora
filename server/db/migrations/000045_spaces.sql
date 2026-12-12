-- User-defined spaces for organizing repositories (projects), threads, and sessions.
-- Additive, idempotent, single-transaction migration (no concurrent index builds):
--   - adds spaces and repository_spaces tables,
--   - adds repositories.all_spaces (BOOLEAN NOT NULL DEFAULT FALSE),
--   - seeds a non-deletable 'default' space for every existing user,
--   - backfills 'work' ("Pro") and 'personal' ("Perso") spaces and memberships
--     from repositories.context_tags once on upgrade, marking untagged repositories
--     with all_spaces = TRUE so existing visibility is preserved.
-- repositories.context_tags stays intact during the rollout.

CREATE TABLE IF NOT EXISTS spaces (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key           TEXT NOT NULL
                  CHECK (length(key) BETWEEN 1 AND 40 AND key = lower(key) AND key <> 'all'),
    label         TEXT NOT NULL
                  CHECK (length(label) BETWEEN 1 AND 100),
    is_default    BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_user_id, key)
);

CREATE UNIQUE INDEX IF NOT EXISTS spaces_one_default
    ON spaces (owner_user_id)
    WHERE is_default;

CREATE TABLE IF NOT EXISTS repository_spaces (
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    space_id      BIGINT NOT NULL REFERENCES spaces(id) ON DELETE CASCADE,
    PRIMARY KEY (repository_id, space_id)
);

CREATE INDEX IF NOT EXISTS ix_repository_spaces_space_id
    ON repository_spaces (space_id);

-- Every existing user gets a non-deletable default space.
INSERT INTO spaces (owner_user_id, key, label, is_default)
SELECT u.id, 'default', 'Défaut', TRUE
FROM users u
WHERE NOT EXISTS (
    SELECT 1 FROM spaces s WHERE s.owner_user_id = u.id AND s.is_default
)
ON CONFLICT (owner_user_id, key) DO NOTHING;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'repositories'
          AND column_name = 'all_spaces'
    ) THEN
        ALTER TABLE repositories
            ADD COLUMN all_spaces BOOLEAN NOT NULL DEFAULT FALSE;

        -- Backfill work ("Pro") and personal ("Perso") spaces only for users who
        -- own at least one repository carrying the corresponding legacy context tag.
        INSERT INTO spaces (owner_user_id, key, label, is_default)
        SELECT DISTINCT r.owner_user_id, 'work', 'Pro', FALSE
        FROM repositories r
        WHERE 'work' = ANY(r.context_tags)
        ON CONFLICT (owner_user_id, key) DO NOTHING;

        INSERT INTO spaces (owner_user_id, key, label, is_default)
        SELECT DISTINCT r.owner_user_id, 'personal', 'Perso', FALSE
        FROM repositories r
        WHERE 'personal' = ANY(r.context_tags)
        ON CONFLICT (owner_user_id, key) DO NOTHING;

        -- Populate repository_spaces from existing context_tags.
        INSERT INTO repository_spaces (repository_id, space_id)
        SELECT r.id, s.id
        FROM repositories r
        CROSS JOIN LATERAL unnest(r.context_tags) AS u(tag)
        JOIN spaces s
          ON s.owner_user_id = r.owner_user_id
         AND s.key = u.tag
        ON CONFLICT (repository_id, space_id) DO NOTHING;

        -- Repositories without any legacy tag stay visible across all spaces.
        UPDATE repositories
        SET all_spaces = TRUE
        WHERE cardinality(context_tags) = 0;
    END IF;
END
$$;
