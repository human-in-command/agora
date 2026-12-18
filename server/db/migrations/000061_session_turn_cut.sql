-- A failed turn now keeps its kind (the closed list of apiv3.TurnFailureKind), so
-- that a turn cut by a usage limit ('quota') is a persistent fact of the session
-- rather than something deduced from a text. turn_wait_until dates the wait of a
-- session whose limit lifts within minutes. Both are cleared with the 'turn'
-- failure state by a turn that ends normally.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS turn_failure_kind TEXT
    CHECK (turn_failure_kind IS NULL OR turn_failure_kind IN ('other', 'model_gone', 'sign_in', 'quota', 'network'));

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS turn_wait_until TIMESTAMPTZ;
