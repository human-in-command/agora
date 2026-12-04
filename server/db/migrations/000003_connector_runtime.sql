-- Connector runtime operational tables: permission prompts, interactive tool
-- reconnections, turn-wait tracking, live tool connection states, and
-- persistent session deliverer claims.

CREATE TABLE IF NOT EXISTS permission_requests (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    request_id      TEXT NOT NULL UNIQUE
                    CHECK (length(request_id) BETWEEN 1 AND 128),
    machine_id      BIGINT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    session_id      BIGINT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL DEFAULT 'tool'
                    CHECK (length(kind) BETWEEN 1 AND 40),
    tool            TEXT NOT NULL DEFAULT ''
                    CHECK (length(tool) <= 100),
    input           JSONB,
    input_truncated BOOLEAN NOT NULL DEFAULT FALSE,
    input_sha256    TEXT
                    CHECK (input_sha256 IS NULL OR length(input_sha256) <= 128),
    options         JSONB NOT NULL DEFAULT '[]'::jsonb,
    state           TEXT NOT NULL DEFAULT 'open'
                    CHECK (state IN ('open', 'allowed', 'denied', 'expired', 'answered_elsewhere', 'cancelled')),
    decision        TEXT
                    CHECK (decision IS NULL OR length(decision) <= 60),
    reason          TEXT
                    CHECK (reason IS NULL OR length(reason) <= 300),
    decided_by      TEXT
                    CHECK (decided_by IS NULL OR length(decided_by) <= 120),
    since           TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_on      TIMESTAMPTZ NOT NULL,
    decided_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS ix_permission_requests_machine_state
    ON permission_requests (machine_id, state, created_at DESC);
CREATE INDEX IF NOT EXISTS ix_permission_requests_session_state
    ON permission_requests (session_id, state, created_at DESC);

CREATE TABLE IF NOT EXISTS reconnect_streams (
    id            TEXT PRIMARY KEY
                  CHECK (length(id) BETWEEN 1 AND 128),
    machine_id    BIGINT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    owner_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tool          TEXT NOT NULL
                  CHECK (length(tool) BETWEEN 1 AND 40),
    step          TEXT NOT NULL DEFAULT 'request'
                  CHECK (step IN ('request', 'link', 'code', 'verification', 'done', 'failed', 'cancelled', 'expired')),
    url           TEXT
                  CHECK (url IS NULL OR length(url) <= 2048),
    user_code     TEXT
                  CHECK (user_code IS NULL OR length(user_code) <= 120),
    awaiting_code BOOLEAN NOT NULL DEFAULT FALSE,
    code          TEXT
                  CHECK (code IS NULL OR length(code) <= 512),
    message       TEXT
                  CHECK (message IS NULL OR length(message) <= 1000),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS ix_reconnect_streams_machine
    ON reconnect_streams (machine_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS ix_reconnect_streams_owner
    ON reconnect_streams (owner_user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS turn_waits (
    line_id      BIGINT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    session_id   BIGINT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    thread_id    BIGINT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    message_ids  BIGINT[] NOT NULL,
    since        TIMESTAMPTZ NOT NULL,
    delivered_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS ix_turn_waits_session
    ON turn_waits (session_id, delivered_at);
CREATE INDEX IF NOT EXISTS ix_turn_waits_thread
    ON turn_waits (thread_id, session_id);

CREATE TABLE IF NOT EXISTS tool_connections (
    machine_id BIGINT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    tool       TEXT NOT NULL
               CHECK (length(tool) BETWEEN 1 AND 40),
    state      TEXT NOT NULL
               CHECK (state IN ('connected', 'disconnected', 'unknown', 'degraded')),
    since      TIMESTAMPTZ,
    expires_on TIMESTAMPTZ,
    reconnect  BOOLEAN NOT NULL DEFAULT FALSE,
    reason     TEXT
               CHECK (reason IS NULL OR length(reason) <= 300),
    source     TEXT
               CHECK (source IS NULL OR length(source) <= 200),
    pending    INTEGER
               CHECK (pending IS NULL OR pending >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (machine_id, tool)
);

CREATE INDEX IF NOT EXISTS ix_tool_connections_machine_state
    ON tool_connections (machine_id, state);

CREATE TABLE IF NOT EXISTS session_deliverers (
    session_id   BIGINT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    machine_id   BIGINT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    deliverer    TEXT NOT NULL
                 CHECK (deliverer = 'connector'),
    claimed_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS ix_session_deliverers_machine
    ON session_deliverers (machine_id, claimed_at DESC);
