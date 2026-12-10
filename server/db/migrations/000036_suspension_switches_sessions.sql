-- Suspending a subscription switches its open sessions to another one (#176).
-- The mark says which suspensions do: those already in place keep FALSE, so that
-- shipping this rule switches nothing.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE tool_account_choices
    ADD COLUMN IF NOT EXISTS switches_sessions BOOLEAN NOT NULL DEFAULT FALSE;
