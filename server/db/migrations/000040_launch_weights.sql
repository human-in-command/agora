-- How often the owner wants a subscription picked against their others (#258): less,
-- normal or more. It holds for the whole provider; no row means normal.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS launch_weights (
    owner_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider      TEXT NOT NULL,
    weight        TEXT NOT NULL CHECK (weight IN ('less', 'normal', 'more')),
    decided_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_user_id, provider)
);
