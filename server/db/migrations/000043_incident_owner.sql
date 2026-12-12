-- Add owner_user_id to connector_incidents.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE connector_incidents
    ADD COLUMN IF NOT EXISTS owner_user_id BIGINT REFERENCES users(id);

CREATE INDEX IF NOT EXISTS idx_connector_incidents_owner_created
    ON connector_incidents (owner_user_id, created_at DESC);
