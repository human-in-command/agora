-- Per-level model choices (#838): the owner picks, for each cognitive level of a
-- (tool, provider), the one model that serves it — one choice per level, never one
-- rank per model. model_id '' means "no model at this level"; no row means Odea's
-- default. provider '' is the wildcard for every provider of the tool.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.
-- The old user_level_overrides rows are NOT deleted or changed: the code stops
-- reading their positive ranks, and rank = 0 keeps meaning "not used automatically".

CREATE TABLE IF NOT EXISTS user_level_model_choices (
    owner_user_id BIGINT NOT NULL,
    tool TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT '',
    level_rank INT NOT NULL CHECK (level_rank IN (10, 20, 30, 40, 50)),
    model_id TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (owner_user_id, tool, provider, level_rank)
);

CREATE INDEX IF NOT EXISTS idx_user_level_model_choices_owner
    ON user_level_model_choices (owner_user_id);

-- Backfill: existing positive-rank overrides become per-level choices. Two models
-- of one subscription may share a rank, so keep only the latest updated_at per
-- (owner, tool, provider, rank).
INSERT INTO user_level_model_choices (owner_user_id, tool, provider, level_rank, model_id, updated_at)
SELECT DISTINCT ON (owner_user_id, tool, provider, rank)
       owner_user_id, tool, provider, rank, model_id, updated_at
FROM user_level_overrides
WHERE rank > 0
ORDER BY owner_user_id, tool, provider, rank, updated_at DESC
ON CONFLICT DO NOTHING;
