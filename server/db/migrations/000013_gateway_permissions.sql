-- Add granular permission modes for guest gateways and gateway proposals.
-- Additive migration: single-transaction safe, no CONCURRENTLY.

ALTER TABLE gateways
    ADD COLUMN IF NOT EXISTS permissions TEXT NOT NULL DEFAULT 'read_write';

ALTER TABLE gateways DROP CONSTRAINT IF EXISTS gateways_permissions_check;
ALTER TABLE gateways ADD CONSTRAINT gateways_permissions_check
    CHECK (permissions IN ('read_write', 'read_only', 'write_only', 'read_ask'));

ALTER TABLE gateway_proposals
    ADD COLUMN IF NOT EXISTS permissions TEXT NOT NULL DEFAULT 'read_write';

ALTER TABLE gateway_proposals DROP CONSTRAINT IF EXISTS gateway_proposals_permissions_check;
ALTER TABLE gateway_proposals ADD CONSTRAINT gateway_proposals_permissions_check
    CHECK (permissions IN ('read_write', 'read_only', 'write_only', 'read_ask'));
