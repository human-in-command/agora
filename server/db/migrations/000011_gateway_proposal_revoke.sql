-- Allow agent sessions to propose revoking an existing guest gateway for
-- operator approval.
-- Additive migration: single-transaction safe, no CONCURRENTLY.

ALTER TABLE gateway_proposals DROP CONSTRAINT IF EXISTS gateway_proposals_action_check;
ALTER TABLE gateway_proposals ADD CONSTRAINT gateway_proposals_action_check
    CHECK (action IN ('create', 'rearm', 'extend', 'revoke'));
