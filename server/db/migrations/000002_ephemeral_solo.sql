-- ============================================================================
-- Agora Solo Profile: Optional Ephemeral UNLOGGED Tables
--
-- Applied ONLY in Solo profile (PostgreSQL without Valkey).
-- UNLOGGED tables bypass PostgreSQL WAL for high-churn ephemeral state and are
-- automatically truncated on crash recovery, matching Valkey TTL semantics.
-- In Cluster profile, the EphemeralStore port is backed by Valkey instead.
-- ============================================================================

CREATE UNLOGGED TABLE ephemeral_session_presence (
    session_id      BIGINT PRIMARY KEY,
    last_seen_at    TIMESTAMPTZ NOT NULL,
    last_pulse_at   TIMESTAMPTZ,
    pulse_state     TEXT
                    CHECK (pulse_state IS NULL OR pulse_state IN ('alive_idle', 'alive_busy')),
    waiting_until   TIMESTAMPTZ,
    last_read_at    TIMESTAMPTZ,
    presence        TEXT
                    CHECK (presence IS NULL OR presence IN ('available', 'busy', 'away')),
    presence_note   TEXT
                    CHECK (presence_note IS NULL OR length(presence_note) BETWEEN 1 AND 120),
    presence_at     TIMESTAMPTZ,
    in_turn         BOOLEAN,
    activity_state  TEXT
                    CHECK (activity_state IS NULL OR activity_state IN ('working', 'waiting', 'idle', 'unknown')),
    activity_detail TEXT
                    CHECK (activity_detail IS NULL OR length(activity_detail) BETWEEN 1 AND 40),
    activity_since  TIMESTAMPTZ,
    activity_at     TIMESTAMPTZ,
    expires_at      TIMESTAMPTZ NOT NULL
);

CREATE INDEX ix_ephemeral_session_presence_expires
    ON ephemeral_session_presence (expires_at);

CREATE UNLOGGED TABLE ephemeral_rate_limits (
    key        TEXT PRIMARY KEY
               CHECK (length(key) BETWEEN 1 AND 80),
    failures   INTEGER NOT NULL DEFAULT 0 CHECK (failures >= 0),
    locks      INTEGER NOT NULL DEFAULT 0 CHECK (locks >= 0),
    until_at   TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX ix_ephemeral_rate_limits_expires
    ON ephemeral_rate_limits (expires_at);

CREATE UNLOGGED TABLE ephemeral_kv (
    key        TEXT PRIMARY KEY
               CHECK (length(key) BETWEEN 1 AND 255),
    value      BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX ix_ephemeral_kv_expires
    ON ephemeral_kv (expires_at);

CREATE UNLOGGED TABLE ephemeral_locks (
    name       TEXT PRIMARY KEY
               CHECK (length(name) BETWEEN 1 AND 120),
    owner      TEXT NOT NULL
               CHECK (length(owner) BETWEEN 1 AND 120),
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX ix_ephemeral_locks_expires
    ON ephemeral_locks (expires_at);
