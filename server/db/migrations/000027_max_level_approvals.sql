-- Record each human message spent to approve a max-tier launch or handoff
-- requested by an agent (--approved-by): one message approves one launch.
-- The primary key on message_id is the single-use guarantee.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

CREATE TABLE IF NOT EXISTS max_level_approvals (
    message_id          BIGINT PRIMARY KEY REFERENCES messages(id),
    purpose             TEXT NOT NULL CHECK (purpose IN ('spawn', 'handoff')),
    action_id           BIGINT REFERENCES actions(id),
    handoff_id          BIGINT REFERENCES handoffs(id),
    consumed_by_agent   BIGINT REFERENCES agents(id),
    consumed_by_session BIGINT REFERENCES sessions(id),
    consumed_at         TIMESTAMPTZ NOT NULL
);
