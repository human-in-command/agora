-- Operator billing tier override ('free' / 'paid', or NULL for Auto) on tool_accounts (#503).
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE tool_accounts
    ADD COLUMN IF NOT EXISTS billing_tier_override TEXT;

ALTER TABLE tool_accounts
    DROP CONSTRAINT IF EXISTS tool_accounts_billing_tier_override_check;

ALTER TABLE tool_accounts
    ADD CONSTRAINT tool_accounts_billing_tier_override_check
    CHECK (billing_tier_override IN ('free', 'paid'));

ALTER TABLE tool_accounts
    ADD COLUMN IF NOT EXISTS billing_tier_override_at TIMESTAMPTZ;
