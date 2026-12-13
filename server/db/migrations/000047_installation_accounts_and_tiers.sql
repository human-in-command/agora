-- Multiple accounts per machine installation, generic local account type,
-- billing tiers (local/free/paid), preferred tool, auto_pick opt-in, and
-- provider-scoped user level overrides (#462).
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

-- 1. Extend tool_accounts.type to include 'local', add billing_tier and preferred_tool.
ALTER TABLE tool_accounts
    DROP CONSTRAINT IF EXISTS tool_accounts_type_check;

ALTER TABLE tool_accounts
    ADD CONSTRAINT tool_accounts_type_check
    CHECK (type IN ('subscription', 'api', 'local'));

ALTER TABLE tool_accounts
    ADD COLUMN IF NOT EXISTS billing_tier TEXT NOT NULL DEFAULT 'paid';

ALTER TABLE tool_accounts
    DROP CONSTRAINT IF EXISTS tool_accounts_billing_tier_check;

ALTER TABLE tool_accounts
    ADD CONSTRAINT tool_accounts_billing_tier_check
    CHECK (billing_tier IN ('local', 'free', 'paid'));

ALTER TABLE tool_accounts
    ADD COLUMN IF NOT EXISTS preferred_tool TEXT;

ALTER TABLE tool_accounts
    DROP CONSTRAINT IF EXISTS tool_accounts_preferred_tool_check;

ALTER TABLE tool_accounts
    ADD CONSTRAINT tool_accounts_preferred_tool_check
    CHECK (preferred_tool IS NULL OR length(preferred_tool) BETWEEN 1 AND 40);

-- 2. Extend tool_account_choices.kind with 'auto_pick', preserving the 4 existing values.
ALTER TABLE tool_account_choices
    DROP CONSTRAINT IF EXISTS tool_account_choices_kind_check;

ALTER TABLE tool_account_choices
    ADD CONSTRAINT tool_account_choices_kind_check
    CHECK (kind IN ('manual_only', 'suspended', 'zdr', 'supervised', 'auto_pick'));

-- 3. Scope user_level_overrides by provider in the same transaction.
ALTER TABLE user_level_overrides
    ADD COLUMN IF NOT EXISTS provider TEXT NOT NULL DEFAULT '';

ALTER TABLE user_level_overrides
    DROP CONSTRAINT IF EXISTS user_level_overrides_pkey;

ALTER TABLE user_level_overrides
    ADD CONSTRAINT user_level_overrides_pkey
    PRIMARY KEY (owner_user_id, tool, provider, model_id);

-- 4. Create installation_accounts (N:M between installations and tool_accounts)
--    and backfill idempotently from installations.tool_account_id (legacy column kept).
CREATE TABLE IF NOT EXISTS installation_accounts (
    installation_id BIGINT NOT NULL REFERENCES installations(id) ON DELETE CASCADE,
    tool_account_id BIGINT NOT NULL REFERENCES tool_accounts(id) ON DELETE CASCADE,
    models          JSONB,
    max_slots       INTEGER CHECK (max_slots IS NULL OR max_slots > 0),
    available_slots INTEGER CHECK (available_slots IS NULL OR available_slots >= 0),
    available       BOOLEAN,
    status          TEXT CHECK (status IS NULL OR status IN ('ready', 'busy', 'offline')),
    warm            BOOLEAN,
    measured_at     TIMESTAMPTZ,
    PRIMARY KEY (installation_id, tool_account_id)
);

CREATE INDEX IF NOT EXISTS ix_installation_accounts_account
    ON installation_accounts (tool_account_id);

INSERT INTO installation_accounts (installation_id, tool_account_id, models, measured_at)
SELECT id, tool_account_id, capabilities->'models', measured_at
FROM installations
WHERE tool_account_id IS NOT NULL
ON CONFLICT (installation_id, tool_account_id) DO NOTHING;
