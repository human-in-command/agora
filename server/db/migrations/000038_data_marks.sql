-- The owner's data marks (#211). On a subscription: 'zdr' (confirmed: it guarantees zero
-- data retention; excluded: it does not; no row: not said) and 'supervised' (a company
-- supervises it). On a project: client_zdr, done for a client who requires zero data
-- retention. Nothing is marked at first, so nothing changes.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE tool_account_choices
    DROP CONSTRAINT IF EXISTS tool_account_choices_kind_check;

ALTER TABLE tool_account_choices
    ADD CONSTRAINT tool_account_choices_kind_check
    CHECK (kind IN ('manual_only', 'suspended', 'zdr', 'supervised'));

ALTER TABLE repositories
    ADD COLUMN IF NOT EXISTS client_zdr BOOLEAN NOT NULL DEFAULT FALSE;
