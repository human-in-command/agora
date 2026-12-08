-- Extend gateway_proposals so agent sessions can also propose rearming or
-- extending an existing guest gateway for operator approval.
-- Additive migration: single-transaction safe, no CONCURRENTLY.

ALTER TABLE gateway_proposals
    ADD COLUMN IF NOT EXISTS action TEXT NOT NULL DEFAULT 'create',
    ADD COLUMN IF NOT EXISTS target_gateway_id BIGINT REFERENCES gateways(id) ON DELETE SET NULL;

ALTER TABLE gateway_proposals DROP CONSTRAINT IF EXISTS gateway_proposals_action_check;
ALTER TABLE gateway_proposals ADD CONSTRAINT gateway_proposals_action_check
    CHECK (action IN ('create', 'rearm', 'extend'));
