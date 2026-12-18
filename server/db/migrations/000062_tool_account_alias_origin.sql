-- Who wrote a tool account alias: an operator ('user') or the server when it
-- merged a default account into the only identified account of its provider
-- ('auto'). An automatic alias only holds while that account stays the only
-- identified one of its provider.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE tool_account_aliases
    ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT 'user';

ALTER TABLE tool_account_aliases
    DROP CONSTRAINT IF EXISTS tool_account_aliases_origin_check;

ALTER TABLE tool_account_aliases
    ADD CONSTRAINT tool_account_aliases_origin_check
    CHECK (origin IN ('user', 'auto'));
