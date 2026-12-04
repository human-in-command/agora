-- ============================================================================
-- Agora PostgreSQL 16/17 Baseline Schema
--
-- Clean-room relational schema organized into 8 business aggregates.
-- Conventions:
--   - All identifiers and enum values are strictly English.
--   - Surrogate keys use BIGINT GENERATED ALWAYS AS IDENTITY.
--   - All timestamps are TIMESTAMPTZ (UTC).
--   - Native BOOLEAN and JSONB types replace legacy integer/text encodings.
--   - High-churn real-time session presence and rate limits live in
--     EphemeralStore (Valkey in Cluster profile, UNLOGGED tables in
--     000002_ephemeral_solo.sql in Solo profile).
-- ============================================================================

CREATE EXTENSION IF NOT EXISTS unaccent;

-- Accent-insensitive multi-word full-text search configuration.
-- Uses 'simple' dictionary so technical terms, handles, and multilingual text
-- are tokenized without language-specific stemming distortion.
CREATE TEXT SEARCH CONFIGURATION agora_search (COPY = simple);
ALTER TEXT SEARCH CONFIGURATION agora_search
    ALTER MAPPING FOR hword, hword_part, word
    WITH unaccent, simple;

-- ============================================================================
-- AGGREGATE 1: IDENTITY, TENANTS & AUTHENTICATION
-- ============================================================================

CREATE TABLE users (
    id                       BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    login                    TEXT NOT NULL UNIQUE
                             CHECK (length(login) BETWEEN 2 AND 63),
    display_name             TEXT NOT NULL
                             CHECK (length(display_name) BETWEEN 1 AND 100),
    email                    TEXT NOT NULL
                             CHECK (length(email) BETWEEN 3 AND 254
                                    AND email = lower(email)
                                    AND position('@' IN email) > 1),
    platform_admin           BOOLEAN NOT NULL DEFAULT FALSE,
    state                    TEXT NOT NULL DEFAULT 'active'
                             CHECK (state IN ('active', 'suspended')),
    display                  TEXT
                             CHECK (display IS NULL OR display IN ('inline', 'large')),
    auto_successor           BOOLEAN NOT NULL DEFAULT FALSE,
    auto_successor_threshold INTEGER
                             CHECK (auto_successor_threshold IS NULL
                                    OR auto_successor_threshold BETWEEN 150000 AND 900000),
    auto_switch_on_quota     BOOLEAN NOT NULL DEFAULT FALSE,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX ux_users_email ON users (lower(email));

CREATE TABLE organizations (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE
               CHECK (length(name) BETWEEN 1 AND 100),
    state      TEXT NOT NULL DEFAULT 'active'
               CHECK (state IN ('active', 'suspended')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE memberships (
    organization_id BIGINT NOT NULL REFERENCES organizations(id),
    user_id         BIGINT NOT NULL REFERENCES users(id),
    role            TEXT NOT NULL
                    CHECK (role IN ('owner', 'admin', 'member', 'guest')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, user_id)
);

CREATE INDEX ix_memberships_user ON memberships (user_id);

CREATE TABLE teams (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id BIGINT NOT NULL REFERENCES organizations(id),
    name            TEXT NOT NULL
                    CHECK (length(name) BETWEEN 1 AND 100),
    is_default      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (organization_id, name)
);

CREATE UNIQUE INDEX ux_teams_default
    ON teams (organization_id)
    WHERE is_default = TRUE;

CREATE TABLE team_members (
    team_id    BIGINT NOT NULL REFERENCES teams(id),
    user_id    BIGINT NOT NULL REFERENCES users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (team_id, user_id)
);

CREATE INDEX ix_team_members_user ON team_members (user_id);

CREATE TABLE invitations (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code_hash          TEXT NOT NULL UNIQUE
                       CHECK (length(code_hash) = 64),
    organization_id    BIGINT NOT NULL REFERENCES organizations(id),
    team_id            BIGINT REFERENCES teams(id),
    role               TEXT NOT NULL
                       CHECK (role IN ('owner', 'admin', 'member', 'guest')),
    label              TEXT
                       CHECK (label IS NULL OR length(label) BETWEEN 1 AND 100),
    email              TEXT
                       CHECK (email IS NULL
                              OR (length(email) BETWEEN 3 AND 254
                                  AND email = lower(email)
                                  AND position('@' IN email) > 1)),
    created_by_user_id BIGINT NOT NULL REFERENCES users(id),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at         TIMESTAMPTZ NOT NULL,
    used_at            TIMESTAMPTZ,
    used_by_user_id    BIGINT REFERENCES users(id),
    revoked_at         TIMESTAMPTZ,
    CHECK ((used_at IS NULL) = (used_by_user_id IS NULL)),
    CHECK (used_at IS NULL OR revoked_at IS NULL)
);

CREATE INDEX ix_invitations_org ON invitations (organization_id, created_at DESC);

CREATE TABLE auth_factors (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id       BIGINT NOT NULL REFERENCES users(id),
    kind          TEXT NOT NULL
                  CHECK (kind IN ('code', 'passkey')),
    data          JSONB NOT NULL,
    label         TEXT
                  CHECK (label IS NULL OR length(label) BETWEEN 1 AND 60),
    credential_id TEXT
                  CHECK (credential_id IS NULL OR length(credential_id) BETWEEN 1 AND 1400),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at  TIMESTAMPTZ,
    CHECK ((kind = 'passkey') = (credential_id IS NOT NULL))
);

CREATE INDEX ix_auth_factors_user ON auth_factors (user_id);
CREATE UNIQUE INDEX ux_auth_factors_code
    ON auth_factors (user_id)
    WHERE kind = 'code';
CREATE UNIQUE INDEX ux_auth_factors_credential
    ON auth_factors (credential_id)
    WHERE credential_id IS NOT NULL;

CREATE TABLE ui_sessions (
    token_hash TEXT PRIMARY KEY
               CHECK (length(token_hash) = 64),
    user_id    BIGINT NOT NULL REFERENCES users(id),
    short_code BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX ix_ui_sessions_user ON ui_sessions (user_id);
CREATE INDEX ix_ui_sessions_expires ON ui_sessions (expires_at);

CREATE TABLE ui_logins (
    id      BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    ok      BOOLEAN NOT NULL,
    user_id BIGINT REFERENCES users(id),
    ip      TEXT NOT NULL
            CHECK (length(ip) BETWEEN 1 AND 64),
    origin  TEXT NOT NULL
            CHECK (origin IN ('lan', 'public')),
    browser TEXT NOT NULL DEFAULT ''
            CHECK (length(browser) <= 200),
    new_ip  BOOLEAN NOT NULL DEFAULT FALSE,
    method  TEXT NOT NULL DEFAULT 'code'
            CHECK (method IN ('code', 'passkey')),
    seen_at TIMESTAMPTZ,
    CHECK (ok = TRUE OR new_ip = FALSE),
    CHECK (ok = FALSE OR user_id IS NOT NULL)
);

CREATE INDEX ix_ui_logins_at ON ui_logins (at DESC);
CREATE INDEX ix_ui_logins_user_ip
    ON ui_logins (user_id, ip)
    WHERE ok = TRUE;

CREATE TABLE ui_factor_alerts (
    id      BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id),
    at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    action  TEXT NOT NULL
            CHECK (action IN ('added', 'removed')),
    kind    TEXT NOT NULL
            CHECK (kind IN ('code', 'passkey')),
    label   TEXT
            CHECK (label IS NULL OR length(label) BETWEEN 1 AND 60),
    ip      TEXT NOT NULL
            CHECK (length(ip) BETWEEN 1 AND 64),
    origin  TEXT NOT NULL
            CHECK (origin IN ('lan', 'public')),
    browser TEXT NOT NULL DEFAULT ''
            CHECK (length(browser) <= 200),
    seen_at TIMESTAMPTZ
);

CREATE INDEX ix_ui_factor_alerts_unseen
    ON ui_factor_alerts (user_id)
    WHERE seen_at IS NULL;

CREATE TABLE auth_refusals (
    reason    TEXT NOT NULL,
    subject   TEXT NOT NULL,
    source_ip TEXT NOT NULL,
    first_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    count     INTEGER NOT NULL DEFAULT 1 CHECK (count >= 1),
    PRIMARY KEY (reason, subject, source_ip)
);

CREATE TABLE platform_settings (
    key        TEXT PRIMARY KEY
               CHECK (length(key) BETWEEN 1 AND 60),
    value      TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE presets (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES users(id),
    title         TEXT NOT NULL
                  CHECK (length(title) BETWEEN 1 AND 100),
    content       TEXT NOT NULL
                  CHECK (length(content) >= 1),
    place         TEXT NOT NULL DEFAULT 'thread'
                  CHECK (place IN ('thread', 'for_you', 'both')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_presets_owner ON presets (owner_user_id);

CREATE TABLE repo_colors (
    owner_user_id BIGINT NOT NULL REFERENCES users(id),
    repo          TEXT NOT NULL,
    slot          INTEGER NOT NULL CHECK (slot >= 0),
    color         TEXT
                  CHECK (color IS NULL OR color ~ '^#[0-9a-f]{6}$'),
    set_by        TEXT,
    set_at        TIMESTAMPTZ,
    PRIMARY KEY (owner_user_id, repo)
);

CREATE TABLE forge_aliases (
    id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id  BIGINT NOT NULL REFERENCES users(id),
    alias_host     TEXT NOT NULL
                   CHECK (length(alias_host) BETWEEN 1 AND 255),
    canonical_host TEXT NOT NULL
                   CHECK (length(canonical_host) BETWEEN 1 AND 255),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by     TEXT NOT NULL
                   CHECK (length(created_by) BETWEEN 1 AND 120),
    UNIQUE (owner_user_id, alias_host)
);

CREATE INDEX ix_forge_aliases_owner ON forge_aliases (owner_user_id);

-- ============================================================================
-- AGGREGATE 2: FLEET, MACHINES, AGENTS & SESSIONS
-- (Tool accounts & installations are defined before sessions due to FK order.)
-- ============================================================================

CREATE TABLE machines (
    id                     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id          BIGINT NOT NULL REFERENCES users(id),
    name                   TEXT NOT NULL
                           CHECK (length(name) BETWEEN 1 AND 63),
    kind                   TEXT NOT NULL
                           CHECK (kind IN ('machine', 'application')),
    is_operator            BOOLEAN NOT NULL DEFAULT FALSE,
    is_interface           BOOLEAN NOT NULL DEFAULT FALSE,
    system                 JSONB,
    capabilities           JSONB,
    merged_into_machine_id BIGINT REFERENCES machines(id),
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    retired_at             TIMESTAMPTZ,
    UNIQUE (owner_user_id, name)
);

CREATE INDEX ix_machines_owner ON machines (owner_user_id) WHERE retired_at IS NULL;

CREATE TABLE enrollments (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id    BIGINT REFERENCES users(id),
    device_code_hash TEXT NOT NULL UNIQUE,
    user_code        TEXT NOT NULL
                     CHECK (length(user_code) = 6),
    machine_name     TEXT NOT NULL,
    account          TEXT
                     CHECK (account IS NULL OR length(account) BETWEEN 1 AND 63),
    kind             TEXT NOT NULL
                     CHECK (kind IN ('machine', 'application')),
    state            TEXT NOT NULL DEFAULT 'pending'
                     CHECK (state IN ('pending', 'approved', 'rejected', 'delivered', 'expired')),
    requested_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at       TIMESTAMPTZ NOT NULL,
    requested_ip     TEXT,
    interval_seconds INTEGER NOT NULL CHECK (interval_seconds > 0),
    last_poll_at     TIMESTAMPTZ,
    polls_count      INTEGER NOT NULL DEFAULT 0 CHECK (polls_count >= 0),
    decided_at       TIMESTAMPTZ,
    decided_by       TEXT,
    decision_note    TEXT,
    replace_active   BOOLEAN NOT NULL DEFAULT FALSE,
    delivered_at     TIMESTAMPTZ
);

CREATE INDEX ix_enrollments_state ON enrollments (state, expires_at);
CREATE UNIQUE INDEX ux_enrollments_active_code
    ON enrollments (user_code)
    WHERE state IN ('pending', 'approved');

CREATE TABLE machine_tokens (
    id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    machine_id     BIGINT NOT NULL REFERENCES machines(id),
    token_hash     TEXT NOT NULL UNIQUE,
    issued_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    issued_via     TEXT NOT NULL
                   CHECK (issued_via IN ('enrollment', 'bootstrap')),
    enrollment_id  BIGINT REFERENCES enrollments(id),
    revoked_at     TIMESTAMPTZ,
    revoked_by     TEXT,
    revoked_reason TEXT,
    last_ip        TEXT,
    last_used_at   TIMESTAMPTZ,
    uses_count     BIGINT NOT NULL DEFAULT 0 CHECK (uses_count >= 0),
    CHECK ((revoked_at IS NULL) = (revoked_reason IS NULL))
);

CREATE UNIQUE INDEX ux_machine_tokens_active
    ON machine_tokens (machine_id)
    WHERE revoked_at IS NULL;

CREATE TABLE installation_codes (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id BIGINT REFERENCES users(id),
    code_hash     TEXT NOT NULL UNIQUE
                  CHECK (length(code_hash) = 64),
    machine_id    BIGINT REFERENCES machines(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by    TEXT NOT NULL
                  CHECK (length(created_by) BETWEEN 1 AND 100),
    expires_at    TIMESTAMPTZ NOT NULL,
    used_at       TIMESTAMPTZ,
    used_machine  TEXT,
    used_ip       TEXT,
    token_id      BIGINT REFERENCES machine_tokens(id),
    CHECK ((used_at IS NULL) = (token_id IS NULL))
);

CREATE INDEX ix_installation_codes_active
    ON installation_codes (expires_at)
    WHERE used_at IS NULL;

CREATE TABLE agents (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    machine_id   BIGINT NOT NULL REFERENCES machines(id),
    agent_type   TEXT NOT NULL,
    name         TEXT NOT NULL
                 CHECK (length(name) BETWEEN 2 AND 63),
    repo         TEXT NOT NULL,
    user_id      BIGINT REFERENCES users(id),
    display      TEXT
                 CHECK (display IS NULL OR display IN ('inline', 'large')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (machine_id, name),
    CHECK ((agent_type = 'human') = (user_id IS NOT NULL))
);

CREATE INDEX ix_agents_user ON agents (user_id) WHERE user_id IS NOT NULL;

CREATE TABLE ignored_repositories (
    machine_id BIGINT NOT NULL REFERENCES machines(id),
    key        TEXT NOT NULL
               CHECK (length(key) BETWEEN 1 AND 1024),
    ignored_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ignored_by TEXT NOT NULL
               CHECK (length(ignored_by) BETWEEN 1 AND 100),
    PRIMARY KEY (machine_id, key)
);

-- ============================================================================
-- AGGREGATE 3 (PART A): TOOL ACCOUNTS, INSTALLATIONS & QUOTAS
-- ============================================================================

CREATE TABLE tool_accounts (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES users(id),
    provider      TEXT NOT NULL
                  CHECK (length(provider) BETWEEN 1 AND 40),
    label         TEXT NOT NULL
                  CHECK (length(label) BETWEEN 1 AND 100),
    type          TEXT NOT NULL
                  CHECK (type IN ('subscription', 'api')),
    capabilities  JSONB,
    key           TEXT NOT NULL
                  CHECK (length(key) BETWEEN 3 AND 300),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_user_id, key)
);

CREATE TABLE tool_account_aliases (
    owner_user_id   BIGINT NOT NULL REFERENCES users(id),
    key             TEXT NOT NULL
                    CHECK (length(key) BETWEEN 3 AND 300),
    tool_account_id BIGINT NOT NULL REFERENCES tool_accounts(id),
    machine         TEXT NOT NULL
                    CHECK (length(machine) BETWEEN 1 AND 63),
    set_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    set_by_user     TEXT NOT NULL
                    CHECK (length(set_by_user) BETWEEN 1 AND 100),
    PRIMARY KEY (owner_user_id, key)
);

CREATE TABLE tool_account_choices (
    tool_account_id BIGINT NOT NULL REFERENCES tool_accounts(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL
                    CHECK (kind IN ('manual_only')),
    state           TEXT NOT NULL
                    CHECK (state IN ('confirmed', 'excluded')),
    decided_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_by      TEXT NOT NULL
                    CHECK (length(decided_by) BETWEEN 1 AND 100),
    PRIMARY KEY (tool_account_id, kind)
);

CREATE TABLE installations (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    machine_id         BIGINT NOT NULL REFERENCES machines(id),
    tool               TEXT NOT NULL
                       CHECK (length(tool) BETWEEN 1 AND 40),
    version            TEXT
                       CHECK (version IS NULL OR length(version) BETWEEN 1 AND 40),
    tool_account_id    BIGINT REFERENCES tool_accounts(id),
    capabilities       JSONB,
    measured_at        TIMESTAMPTZ,
    tested_min_version TEXT
                       CHECK (tested_min_version IS NULL OR length(tested_min_version) BETWEEN 1 AND 40),
    tested_max_version TEXT
                       CHECK (tested_max_version IS NULL OR length(tested_max_version) BETWEEN 1 AND 40),
    compat_status      TEXT NOT NULL DEFAULT 'unknown'
                       CHECK (compat_status IN ('supported', 'untested_newer', 'unsupported_older', 'unknown')),
    UNIQUE (machine_id, tool)
);

CREATE TABLE inventory_choices (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    machine_id BIGINT NOT NULL REFERENCES machines(id),
    kind       TEXT NOT NULL
               CHECK (kind IN ('tool', 'root', 'tool_account', 'repository', 'trusted_root', 'repository_zdr')),
    key        TEXT NOT NULL
               CHECK (length(key) BETWEEN 1 AND 1024),
    state      TEXT NOT NULL
               CHECK (state IN ('confirmed', 'excluded')),
    decided_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_by TEXT NOT NULL
               CHECK (length(decided_by) BETWEEN 1 AND 100),
    UNIQUE (machine_id, kind, key)
);

CREATE TABLE quotas (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tool_account_id BIGINT NOT NULL REFERENCES tool_accounts(id),
    scope           TEXT NOT NULL DEFAULT ''
                    CHECK (length(scope) <= 40),
    window_name     TEXT NOT NULL
                    CHECK (length(window_name) BETWEEN 1 AND 40),
    utilization     DOUBLE PRECISION
                    CHECK (utilization IS NULL OR utilization >= 0),
    resets_at       TIMESTAMPTZ,
    measured_at     TIMESTAMPTZ NOT NULL,
    source          TEXT NOT NULL
                    CHECK (length(source) BETWEEN 1 AND 200),
    reliability     TEXT NOT NULL
                    CHECK (reliability IN ('official', 'observed', 'assumed')),
    machine         TEXT
                    CHECK (machine IS NULL OR length(machine) BETWEEN 1 AND 63),
    UNIQUE (tool_account_id, scope, window_name)
);

CREATE TABLE quota_history (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id   BIGINT NOT NULL REFERENCES users(id),
    tool_account_id BIGINT NOT NULL REFERENCES tool_accounts(id),
    scope           TEXT NOT NULL DEFAULT ''
                    CHECK (length(scope) <= 40),
    window_name     TEXT NOT NULL
                    CHECK (length(window_name) BETWEEN 1 AND 40),
    utilization     DOUBLE PRECISION
                    CHECK (utilization IS NULL OR utilization >= 0),
    resets_at       TIMESTAMPTZ,
    measured_at     TIMESTAMPTZ NOT NULL
);

-- Tenant-first index for user quota dashboards and rolling 7-day retention sweeps.
CREATE INDEX ix_quota_history_tenant
    ON quota_history (owner_user_id, tool_account_id, window_name, measured_at DESC);

-- ============================================================================
-- AGGREGATE 8 (CORE): REPOSITORIES (referenced by sessions.repository_id)
-- ============================================================================

CREATE TABLE repositories (
    id                  BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id       BIGINT NOT NULL REFERENCES users(id),
    canonical_key       TEXT NOT NULL
                        CHECK (length(canonical_key) BETWEEN 1 AND 512),
    display_name        TEXT NOT NULL
                        CHECK (length(display_name) BETWEEN 1 AND 200),
    status              TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'archived')),
    current_version     INTEGER NOT NULL DEFAULT 0 CHECK (current_version >= 0),
    verified_at         TIMESTAMPTZ,
    verified_by         TEXT
                        CHECK (verified_by IS NULL OR length(verified_by) BETWEEN 1 AND 120),
    mark                TEXT
                        CHECK (mark IS NULL OR mark IN ('to_review', 'disputed')),
    mark_reason         TEXT
                        CHECK (mark_reason IS NULL OR length(mark_reason) <= 1000),
    mark_at             TIMESTAMPTZ,
    mark_by             TEXT
                        CHECK (mark_by IS NULL OR length(mark_by) <= 120),
    responder_agent_id  BIGINT REFERENCES agents(id),
    responder_confirmed BOOLEAN NOT NULL DEFAULT FALSE,
    responder_suggested TEXT
                        CHECK (responder_suggested IS NULL OR length(responder_suggested) <= 120),
    merged_into_id      BIGINT REFERENCES repositories(id),
    merged_at           TIMESTAMPTZ,
    merged_by           TEXT
                        CHECK (merged_by IS NULL OR length(merged_by) <= 120),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_user_id, canonical_key),
    UNIQUE (owner_user_id, display_name)
);

CREATE INDEX ix_repositories_owner ON repositories (owner_user_id, status);

-- ============================================================================
-- AGGREGATE 2 (CONTINUED): SESSIONS, METRICS, WELCOMES & ACTIVITY
--
-- The legacy 59-column sessions table is split cleanly into:
--   1. sessions         (durable identity, lifecycle, cursors, bindings)
--   2. session_metrics  (1:1 durable context & token measurements)
--   3. EphemeralStore   (high-churn presence, pulse, activity_state, in_turn)
-- ============================================================================

CREATE TABLE sessions (
    id                        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    agent_id                  BIGINT NOT NULL REFERENCES agents(id),
    code                      TEXT NOT NULL UNIQUE
                              CHECK (length(code) = 5),
    role                      TEXT
                              CHECK (role IS NULL OR length(role) BETWEEN 1 AND 60),
    session_key               TEXT,
    adapter                   TEXT NOT NULL,
    wake_mode                 TEXT NOT NULL
                              CHECK (wake_mode IN ('push', 'poll')),
    started_at                TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    ended_at                  TIMESTAMPTZ,
    end_reason                TEXT
                              CHECK (end_reason IS NULL OR end_reason IN ('restarted', 'detached', 'expired', 'token_revoked')),
    relaunch_of               BIGINT REFERENCES sessions(id),
    relaunch_state            TEXT NOT NULL DEFAULT 'none'
                              CHECK (relaunch_state IN ('none', 'question', 'restarted', 'parallel')),
    inbox_msg_cursor          BIGINT NOT NULL DEFAULT 0 CHECK (inbox_msg_cursor >= 0),
    inbox_bc_cursor           BIGINT NOT NULL DEFAULT 0 CHECK (inbox_bc_cursor >= 0),
    push_paused_at            TIMESTAMPTZ,
    pid                       INTEGER,
    cwd                       TEXT,
    shell                     TEXT
                              CHECK (shell IS NULL OR length(shell) BETWEEN 1 AND 40),
    installation_id           BIGINT REFERENCES installations(id),
    tool_account_id           BIGINT REFERENCES tool_accounts(id),
    capabilities              JSONB,
    model                     TEXT
                              CHECK (model IS NULL OR length(model) BETWEEN 1 AND 100),
    reasoning                 TEXT
                              CHECK (reasoning IS NULL OR length(reasoning) BETWEEN 1 AND 40),
    deliverer                 TEXT
                              CHECK (deliverer IS NULL OR deliverer = 'connector'),
    deliverer_at              TIMESTAMPTZ,
    auto_successor_excluded   BOOLEAN NOT NULL DEFAULT FALSE,
    auto_successor_refused_at TIMESTAMPTZ,
    delivery_blocked          TEXT
                              CHECK (delivery_blocked IS NULL OR length(delivery_blocked) BETWEEN 1 AND 200),
    delivery_blocked_at       TIMESTAMPTZ,
    repo_remote               TEXT
                              CHECK (repo_remote IS NULL OR length(repo_remote) <= 512),
    repo_root                 TEXT
                              CHECK (repo_root IS NULL OR length(repo_root) <= 1024),
    repository_id             BIGINT REFERENCES repositories(id),
    end_prompt_at             TIMESTAMPTZ,
    CHECK ((ended_at IS NULL) = (end_reason IS NULL))
);

CREATE INDEX ix_sessions_agent ON sessions (agent_id, ended_at);
CREATE UNIQUE INDEX ux_sessions_open_key
    ON sessions (agent_id, session_key)
    WHERE session_key IS NOT NULL AND ended_at IS NULL;

CREATE TABLE session_metrics (
    session_id           BIGINT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    context_used         INTEGER CHECK (context_used IS NULL OR context_used >= 0),
    context_max          INTEGER CHECK (context_max IS NULL OR context_max > 0),
    tokens_input         BIGINT CHECK (tokens_input IS NULL OR tokens_input >= 0),
    tokens_output        BIGINT CHECK (tokens_output IS NULL OR tokens_output >= 0),
    tokens_cache_read    BIGINT CHECK (tokens_cache_read IS NULL OR tokens_cache_read >= 0),
    tokens_cache_write   BIGINT CHECK (tokens_cache_write IS NULL OR tokens_cache_write >= 0),
    tokens_request_count INTEGER CHECK (tokens_request_count IS NULL OR tokens_request_count >= 0),
    tokens_at            TIMESTAMPTZ,
    nature               TEXT CHECK (nature IS NULL OR nature IN ('fill', 'cumulative')),
    metric_state         TEXT CHECK (metric_state IS NULL OR metric_state IN ('ok', 'failed')),
    metric_reason        TEXT CHECK (metric_reason IS NULL OR length(metric_reason) BETWEEN 1 AND 300),
    measured_at          TIMESTAMPTZ,
    measured_for         TIMESTAMPTZ
);

CREATE TABLE served_welcomes (
    session_id     BIGINT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    tool           TEXT NOT NULL
                   CHECK (length(tool) BETWEEN 1 AND 40),
    source         TEXT NOT NULL
                   CHECK (length(source) BETWEEN 1 AND 20),
    body           TEXT NOT NULL
                   CHECK (length(body) <= 64000),
    characters     INTEGER NOT NULL CHECK (characters >= 0),
    bytes          INTEGER NOT NULL CHECK (bytes >= 0),
    max_characters INTEGER NOT NULL CHECK (max_characters >= 0),
    max_bytes      INTEGER NOT NULL CHECK (max_bytes >= 0),
    is_short       BOOLEAN NOT NULL,
    served_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE activity_minutes (
    session_id        BIGINT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    minute            TIMESTAMPTZ NOT NULL,
    working_seconds   INTEGER NOT NULL DEFAULT 0 CHECK (working_seconds >= 0),
    input_tokens      BIGINT NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens     BIGINT NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    cache_read_tokens BIGINT NOT NULL DEFAULT 0 CHECK (cache_read_tokens >= 0),
    cache_write_tokens BIGINT NOT NULL DEFAULT 0 CHECK (cache_write_tokens >= 0),
    requests          INTEGER NOT NULL DEFAULT 0 CHECK (requests >= 0),
    PRIMARY KEY (session_id, minute)
);

CREATE INDEX ix_activity_minutes_minute ON activity_minutes (minute);

CREATE TABLE audit_log (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at                   TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_kind           TEXT NOT NULL
                         CHECK (actor_kind IN ('user', 'agent', 'service', 'system')),
    actor_user_id        BIGINT REFERENCES users(id),
    actor_agent_id       BIGINT REFERENCES agents(id),
    actor_session_id     BIGINT REFERENCES sessions(id),
    on_behalf_of_user_id BIGINT REFERENCES users(id),
    action               TEXT NOT NULL
                         CHECK (length(action) BETWEEN 1 AND 80),
    object_type          TEXT
                         CHECK (object_type IS NULL OR length(object_type) BETWEEN 1 AND 40),
    object_id            BIGINT,
    details              JSONB,
    CHECK (actor_kind <> 'user' OR actor_user_id IS NOT NULL),
    CHECK (actor_kind <> 'agent' OR actor_agent_id IS NOT NULL)
);

CREATE INDEX ix_audit_log_behalf
    ON audit_log (on_behalf_of_user_id, at DESC)
    WHERE on_behalf_of_user_id IS NOT NULL;
CREATE INDEX ix_audit_log_at ON audit_log (at DESC);

CREATE TABLE write_refusals (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    session_id BIGINT REFERENCES sessions(id),
    agent_id   BIGINT REFERENCES agents(id),
    -- Intentionally no FK: unknown-thread refusals reference non-existent thread IDs.
    thread_id  BIGINT,
    operation  TEXT NOT NULL
               CHECK (operation IN ('message')),
    status     INTEGER NOT NULL CHECK (status BETWEEN 400 AND 599),
    code       TEXT NOT NULL
               CHECK (length(code) BETWEEN 1 AND 60),
    user_agent TEXT
               CHECK (user_agent IS NULL OR length(user_agent) <= 200)
);

CREATE INDEX ix_write_refusals_at ON write_refusals (at DESC);
CREATE INDEX ix_write_refusals_session ON write_refusals (session_id, thread_id, at DESC);

-- ============================================================================
-- AGGREGATE 4: THREADS, MESSAGES, REQUESTS & GOVERNANCE
-- ============================================================================

CREATE TABLE threads (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    type             TEXT NOT NULL DEFAULT 'closed'
                     CHECK (type IN ('closed')),
    subject          TEXT NOT NULL
                     CHECK (length(subject) BETWEEN 3 AND 200),
    created_by       BIGINT NOT NULL REFERENCES agents(id),
    created_session  BIGINT REFERENCES sessions(id),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    state            TEXT NOT NULL DEFAULT 'open'
                     CHECK (state IN ('open', 'closed', 'archived')),
    closed_at        TIMESTAMPTZ,
    closed_by        BIGINT REFERENCES agents(id),
    closed_reason    TEXT
                     CHECK (closed_reason IS NULL OR closed_reason IN ('voluntary', 'cold', 'operator')),
    conclusion       TEXT,
    reopened_at      TIMESTAMPTZ,
    archived_at      TIMESTAMPTZ,
    last_message_id  BIGINT,
    last_activity_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    mandate_mode     TEXT NOT NULL DEFAULT 'floating'
                     CHECK (mandate_mode IN ('floating', 'fixed')),
    mandate_holder   BIGINT REFERENCES agents(id),
    mandate_since    TIMESTAMPTZ,
    mandate_session  BIGINT REFERENCES sessions(id),
    refers_to        BIGINT REFERENCES threads(id),
    human_quote      TEXT,
    goal             TEXT
                     CHECK (goal IS NULL OR length(goal) BETWEEN 1 AND 300),
    scope            TEXT NOT NULL
                     CHECK (scope IN ('personal', 'team')),
    owner_user_id    BIGINT REFERENCES users(id),
    team_id          BIGINT REFERENCES teams(id),
    team_visibility  TEXT NOT NULL DEFAULT 'team'
                     CHECK (team_visibility IN ('team', 'participants')
                            AND (team_visibility = 'team' OR scope = 'team')),
    access           TEXT NOT NULL DEFAULT 'invitation'
                     CHECK (access IN ('free', 'invitation')),
    creator_absent   BOOLEAN NOT NULL DEFAULT FALSE,
    search_vector    TSVECTOR GENERATED ALWAYS AS (
                         to_tsvector('agora_search'::regconfig,
                                     COALESCE(subject, '') || ' ' || COALESCE(goal, ''))
                     ) STORED,
    CHECK (state <> 'open' OR closed_at IS NULL),
    CHECK (closed_reason IS DISTINCT FROM 'voluntary' OR conclusion IS NOT NULL),
    CHECK (mandate_mode <> 'fixed' OR mandate_holder IS NOT NULL),
    CHECK ((scope = 'personal' AND owner_user_id IS NOT NULL AND team_id IS NULL)
        OR (scope = 'team' AND team_id IS NOT NULL AND owner_user_id IS NULL))
);

-- Tenant-first indexes for personal and team thread lists.
CREATE INDEX ix_threads_owner_state_activity
    ON threads (owner_user_id, state, last_activity_at DESC)
    WHERE owner_user_id IS NOT NULL;
CREATE INDEX ix_threads_team_state_activity
    ON threads (team_id, state, last_activity_at DESC)
    WHERE team_id IS NOT NULL;
CREATE INDEX ix_threads_state_activity
    ON threads (state, last_activity_at DESC);
CREATE INDEX ix_threads_mandate_session
    ON threads (mandate_session)
    WHERE mandate_session IS NOT NULL;
CREATE INDEX ix_threads_search_vector
    ON threads USING GIN (search_vector);

CREATE TABLE thread_participants (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id  BIGINT NOT NULL REFERENCES threads(id),
    agent_id   BIGINT NOT NULL REFERENCES agents(id),
    session_id BIGINT REFERENCES sessions(id),
    role       TEXT NOT NULL
               CHECK (role IN ('creator', 'member')),
    joined_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    added_by   BIGINT REFERENCES agents(id),
    reads_from BIGINT NOT NULL DEFAULT 0 CHECK (reads_from >= 0)
);

CREATE INDEX ix_thread_participants_agent
    ON thread_participants (agent_id, thread_id);
CREATE UNIQUE INDEX ux_thread_participants_scope
    ON thread_participants (thread_id, agent_id, COALESCE(session_id, 0));

CREATE TABLE thread_steps (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id  BIGINT NOT NULL REFERENCES threads(id),
    body       TEXT NOT NULL
               CHECK (length(body) BETWEEN 1 AND 300),
    status     TEXT NOT NULL DEFAULT 'to_discuss'
               CHECK (status IN ('to_discuss', 'in_progress', 'done')),
    added_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    added_by   BIGINT NOT NULL REFERENCES agents(id),
    status_at  TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_thread_steps_thread ON thread_steps (thread_id, id);
CREATE UNIQUE INDEX ux_thread_steps_in_progress
    ON thread_steps (thread_id)
    WHERE status = 'in_progress';

CREATE TABLE thread_pins (
    user_id   BIGINT NOT NULL REFERENCES users(id),
    thread_id BIGINT NOT NULL REFERENCES threads(id),
    kind      TEXT NOT NULL DEFAULT 'pin'
              CHECK (kind IN ('pin', 'waiting', 'background')),
    note      TEXT,
    pinned_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, thread_id),
    CHECK (note IS NULL OR (kind = 'waiting' AND length(note) <= 120))
);

CREATE TABLE thread_receipts (
    session_id    BIGINT NOT NULL REFERENCES sessions(id),
    thread_id     BIGINT NOT NULL REFERENCES threads(id),
    received_upto BIGINT NOT NULL CHECK (received_upto >= 0),
    received_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    mode          TEXT NOT NULL
                  CHECK (mode IN ('push', 'poll')),
    PRIMARY KEY (session_id, thread_id)
);

-- ============================================================================
-- AGGREGATE 5 (PART A): DECKS & DOCUMENTS (referenced by messages.viewing_doc)
-- ============================================================================

CREATE TABLE decks (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id       BIGINT NOT NULL REFERENCES threads(id),
    title           TEXT NOT NULL
                    CHECK (length(title) BETWEEN 1 AND 200),
    owner_agent     BIGINT NOT NULL REFERENCES agents(id),
    created_session BIGINT REFERENCES sessions(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at     TIMESTAMPTZ,
    archived_by     TEXT,
    nature          TEXT NOT NULL DEFAULT 'decide'
                    CHECK (nature IN ('read', 'decide')),
    choice          JSONB,
    audience        TEXT NOT NULL DEFAULT 'human'
                    CHECK (audience IN ('human', 'agents')),
    pinned_at       TIMESTAMPTZ,
    pinned_by       TEXT
);

CREATE INDEX ix_decks_thread ON decks (thread_id, id);

CREATE TABLE documents (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id       BIGINT NOT NULL REFERENCES threads(id),
    deck_id         BIGINT REFERENCES decks(id),
    title           TEXT NOT NULL
                    CHECK (length(title) BETWEEN 1 AND 200),
    content         TEXT NOT NULL
                    CHECK (length(content) BETWEEN 1 AND 100000),
    created_by      BIGINT NOT NULL REFERENCES agents(id),
    created_session BIGINT REFERENCES sessions(id),
    secret_like     JSONB,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at     TIMESTAMPTZ,
    archived_by     TEXT,
    search_vector   TSVECTOR GENERATED ALWAYS AS (
                        to_tsvector('agora_search'::regconfig,
                                    COALESCE(title, '') || ' ' || COALESCE(content, ''))
                    ) STORED
);

CREATE INDEX ix_documents_thread ON documents (thread_id, id);
CREATE INDEX ix_documents_search_vector ON documents USING GIN (search_vector);

-- ============================================================================
-- AGGREGATE 4 (CONTINUED): MESSAGES, REACTIONS, REQUESTS, DECISIONS, INVITES
-- ============================================================================

CREATE TABLE messages (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id          BIGINT NOT NULL REFERENCES threads(id),
    -- Tenant columns mirror the parent thread for tenant-first indexing.
    owner_user_id      BIGINT REFERENCES users(id),
    team_id            BIGINT REFERENCES teams(id),
    kind               TEXT NOT NULL
                       CHECK (kind IN ('message', 'request', 'system')),
    author_agent       BIGINT REFERENCES agents(id),
    author_session     BIGINT REFERENCES sessions(id),
    caused_by_agent    BIGINT REFERENCES agents(id),
    caused_by_session  BIGINT REFERENCES sessions(id),
    content            TEXT NOT NULL,
    summary            TEXT
                       CHECK (summary IS NULL OR length(summary) <= 200),
    reply_to           BIGINT REFERENCES messages(id),
    reply_to_defaulted BOOLEAN NOT NULL DEFAULT FALSE,
    evidence           JSONB,
    secret_like        JSONB,
    options            JSONB,
    recommended        INTEGER,
    answer_options     JSONB,
    answer_text        TEXT,
    answered_at        TIMESTAMPTZ,
    answered_by        BIGINT REFERENCES agents(id),
    withdrawn_reason   TEXT,
    withdrawn_at       TIMESTAMPTZ,
    withdrawn_by       BIGINT REFERENCES agents(id),
    viewing_doc        BIGINT REFERENCES documents(id),
    for_agent          BIGINT REFERENCES agents(id),
    for_session        BIGINT REFERENCES sessions(id),
    event              TEXT
                       CHECK (event IS NULL OR event IN (
                           'opened', 'invited', 'joined', 'removed', 'closed',
                           'closed_cold', 'reopened', 'renamed', 'goal',
                           'step_added', 'step_status', 'step_removed', 'mandate',
                           'document', 'launch', 'launch_done', 'launch_failed',
                           'end_requested', 'end_done', 'end_failed', 'end_warned',
                           'effort', 'request_withdrawn', 'question_closed', 'wake',
                           'left', 'block_status', 'block_remark', 'document_remark',
                           'waiting_turn'
                       )),
    event_data         JSONB,
    display            TEXT
                       CHECK (display IS NULL OR display IN ('inline', 'large')),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at         TIMESTAMPTZ,
    deleted_by         TEXT,
    deleted_reason     TEXT,
    archived_at        TIMESTAMPTZ,
    archived_by        TEXT,
    search_vector      TSVECTOR GENERATED ALWAYS AS (
                           to_tsvector('agora_search'::regconfig,
                                       COALESCE(content, '') || ' ' || COALESCE(summary, ''))
                       ) STORED,
    CHECK ((owner_user_id IS NOT NULL) <> (team_id IS NOT NULL)),
    CHECK ((kind = 'system') = (author_agent IS NULL)),
    CHECK (kind = 'system' OR caused_by_agent IS NULL),
    CHECK ((deleted_at IS NULL) = (deleted_reason IS NULL))
);

-- Tenant-first indexes for search and cross-thread activity feeds.
CREATE INDEX ix_messages_owner_created
    ON messages (owner_user_id, created_at DESC)
    WHERE owner_user_id IS NOT NULL;
CREATE INDEX ix_messages_team_created
    ON messages (team_id, created_at DESC)
    WHERE team_id IS NOT NULL;
CREATE INDEX ix_messages_thread_id ON messages (thread_id, id);
CREATE INDEX ix_messages_author ON messages (author_agent, id) WHERE author_agent IS NOT NULL;
CREATE INDEX ix_messages_caused_session
    ON messages (caused_by_session)
    WHERE caused_by_session IS NOT NULL;
CREATE INDEX ix_messages_reply_to ON messages (reply_to) WHERE reply_to IS NOT NULL;
CREATE INDEX ix_messages_open_requests
    ON messages (thread_id)
    WHERE kind = 'request' AND deleted_at IS NULL AND withdrawn_at IS NULL;
CREATE INDEX ix_messages_search_vector ON messages USING GIN (search_vector);

CREATE TABLE reactions (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id BIGINT NOT NULL REFERENCES messages(id),
    thread_id  BIGINT NOT NULL REFERENCES threads(id),
    user_id    BIGINT REFERENCES users(id),
    agent_id   BIGINT NOT NULL REFERENCES agents(id),
    session_id BIGINT REFERENCES sessions(id),
    emoji      TEXT NOT NULL
               CHECK (length(emoji) BETWEEN 1 AND 16),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((user_id IS NULL) <> (session_id IS NULL))
);

CREATE INDEX ix_reactions_thread ON reactions (thread_id, message_id);
CREATE UNIQUE INDEX ux_reactions_user
    ON reactions (message_id, user_id, emoji)
    WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX ux_reactions_session
    ON reactions (message_id, session_id, emoji)
    WHERE session_id IS NOT NULL;

CREATE TABLE request_statuses (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id       BIGINT NOT NULL REFERENCES messages(id),
    agent_id         BIGINT NOT NULL REFERENCES agents(id),
    session_id       BIGINT REFERENCES sessions(id),
    received_at      TIMESTAMPTZ,
    received_mode    TEXT
                     CHECK (received_mode IS NULL OR received_mode IN ('push', 'poll')),
    received_session BIGINT REFERENCES sessions(id),
    started_at       TIMESTAMPTZ,
    eta_minutes      INTEGER CHECK (eta_minutes IS NULL OR eta_minutes > 0),
    done_at          TIMESTAMPTZ,
    result           TEXT
                     CHECK (result IS NULL OR length(result) <= 300),
    CHECK ((received_at IS NULL) = (received_mode IS NULL)),
    CHECK (done_at IS NULL OR result IS NOT NULL)
);

CREATE INDEX ix_request_statuses_pending
    ON request_statuses (agent_id, session_id)
    WHERE done_at IS NULL;
CREATE UNIQUE INDEX ux_request_statuses_scope
    ON request_statuses (message_id, agent_id, COALESCE(session_id, 0));

CREATE TABLE decisions (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id     BIGINT NOT NULL REFERENCES threads(id),
    kind          TEXT NOT NULL
                  CHECK (kind IN ('decision', 'mandate', 'rename', 'close', 'reopen')),
    text          TEXT NOT NULL
                  CHECK (length(text) <= 500),
    said_by_human BOOLEAN NOT NULL DEFAULT FALSE,
    author_agent  BIGINT REFERENCES agents(id),
    session_id    BIGINT REFERENCES sessions(id),
    message_id    BIGINT REFERENCES messages(id),
    said_by_agent BIGINT REFERENCES agents(id)
                  CHECK (said_by_agent IS NULL OR said_by_human = TRUE),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (said_by_human = FALSE OR author_agent IS NOT NULL)
);

CREATE INDEX ix_decisions_thread ON decisions (thread_id, id);

CREATE TABLE mandate_transfers (
    id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id      BIGINT NOT NULL REFERENCES threads(id),
    from_agent     BIGINT REFERENCES agents(id),
    to_agent       BIGINT NOT NULL REFERENCES agents(id),
    human_spoke_at TIMESTAMPTZ NOT NULL,
    line           TEXT NOT NULL
                   CHECK (length(line) <= 200),
    session_id     BIGINT REFERENCES sessions(id),
    at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_mandate_transfers_thread ON mandate_transfers (thread_id, id);

CREATE TABLE pending_invitations (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id        BIGINT NOT NULL REFERENCES threads(id),
    agent_id         BIGINT NOT NULL REFERENCES agents(id),
    invited_by       BIGINT REFERENCES agents(id),
    invited_by_kind  TEXT NOT NULL
                     CHECK (invited_by_kind IN ('agent', 'human', 'operator')),
    invited_by_label TEXT NOT NULL
                     CHECK (length(invited_by_label) BETWEEN 1 AND 200),
    include_history  BOOLEAN NOT NULL,
    reads_from       BIGINT NOT NULL CHECK (reads_from >= 0),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at       TIMESTAMPTZ NOT NULL,
    state            TEXT NOT NULL DEFAULT 'pending'
                     CHECK (state IN ('pending', 'accepted', 'expired', 'cancelled')),
    resolved_at      TIMESTAMPTZ,
    session_id       BIGINT REFERENCES sessions(id),
    message_id       BIGINT REFERENCES messages(id)
);

CREATE INDEX ix_pending_invitations_agent ON pending_invitations (agent_id, state);
CREATE INDEX ix_pending_invitations_session
    ON pending_invitations (session_id)
    WHERE session_id IS NOT NULL;
CREATE UNIQUE INDEX ux_pending_invitations_open
    ON pending_invitations (thread_id, agent_id)
    WHERE state = 'pending';

CREATE TABLE entry_requests (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id  BIGINT NOT NULL REFERENCES threads(id),
    agent_id   BIGINT NOT NULL REFERENCES agents(id),
    session_id BIGINT NOT NULL REFERENCES sessions(id),
    reason     TEXT NOT NULL
               CHECK (length(reason) BETWEEN 1 AND 200),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_entry_requests_session
    ON entry_requests (session_id, thread_id, created_at DESC);

CREATE TABLE breadcrumbs (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    to_agent      BIGINT NOT NULL REFERENCES agents(id),
    thread_id     BIGINT REFERENCES threads(id),
    kind          TEXT NOT NULL
                  CHECK (kind IN ('invitation', 'signal', 'life_sign', 'restart', 'reaction')),
    line          TEXT NOT NULL
                  CHECK (length(line) <= 200),
    from_agent    BIGINT REFERENCES agents(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    received_at   TIMESTAMPTZ,
    received_mode TEXT
                  CHECK (received_mode IS NULL OR received_mode IN ('push', 'poll')),
    to_session    BIGINT REFERENCES sessions(id)
);

CREATE INDEX ix_breadcrumbs_recipient ON breadcrumbs (to_agent, id);
CREATE INDEX ix_breadcrumbs_session
    ON breadcrumbs (to_session)
    WHERE to_session IS NOT NULL;
CREATE INDEX ix_breadcrumbs_created ON breadcrumbs (created_at);

-- ============================================================================
-- AGGREGATE 5 (PART B): ATTACHMENTS, BLOCKS, PROPOSALS, VERSIONS & SECRETS
-- ============================================================================

CREATE TABLE attachments (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id       BIGINT NOT NULL REFERENCES threads(id),
    message_id      BIGINT UNIQUE REFERENCES messages(id),
    name            TEXT NOT NULL
                    CHECK (length(name) BETWEEN 1 AND 120),
    content_type    TEXT NOT NULL
                    CHECK (content_type IN (
                        'image/png', 'image/jpeg', 'image/gif', 'image/webp',
                        'application/pdf', 'application/zip',
                        'video/mp4', 'video/webm',
                        'audio/mpeg', 'audio/wav', 'audio/mp4', 'audio/ogg', 'audio/flac',
                        'text/plain', 'application/octet-stream'
                    )),
    size_bytes      BIGINT NOT NULL CHECK (size_bytes BETWEEN 1 AND 104857600),
    sha256          TEXT NOT NULL CHECK (length(sha256) = 64),
    object_key      TEXT NOT NULL UNIQUE
                    CHECK (length(object_key) BETWEEN 1 AND 512),
    created_by      BIGINT NOT NULL REFERENCES agents(id),
    created_session BIGINT REFERENCES sessions(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at     TIMESTAMPTZ,
    archived_by     TEXT
);

CREATE INDEX ix_attachments_thread ON attachments (thread_id, id);

CREATE TABLE blocks (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    deck_id         BIGINT NOT NULL REFERENCES decks(id),
    thread_id       BIGINT NOT NULL REFERENCES threads(id),
    position        INTEGER NOT NULL CHECK (position >= 1),
    type            TEXT NOT NULL
                    CHECK (type IN ('text', 'attachment', 'section')),
    content         TEXT
                    CHECK (content IS NULL OR length(content) BETWEEN 1 AND 100000),
    attachment_id   BIGINT REFERENCES attachments(id),
    caption         TEXT
                    CHECK (caption IS NULL OR length(caption) BETWEEN 1 AND 500),
    -- Status values are validated in the domain layer; NULL for sections.
    status          TEXT,
    version         INTEGER NOT NULL CHECK (version >= 1),
    created_by      BIGINT NOT NULL REFERENCES agents(id),
    created_session BIGINT REFERENCES sessions(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    owner_agent     BIGINT NOT NULL REFERENCES agents(id),
    updated_by      BIGINT NOT NULL REFERENCES agents(id),
    updated_session BIGINT REFERENCES sessions(id),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    archived_at     TIMESTAMPTZ,
    archived_by     BIGINT REFERENCES agents(id),
    secret_like     JSONB,
    CHECK ((type = 'text' AND content IS NOT NULL AND attachment_id IS NULL AND caption IS NULL)
        OR (type = 'section' AND content IS NOT NULL AND (caption IS NULL OR attachment_id IS NOT NULL))
        OR (type = 'attachment' AND content IS NULL AND attachment_id IS NOT NULL))
);

CREATE INDEX ix_blocks_deck ON blocks (deck_id, position);

CREATE TABLE block_proposals (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    block_id        BIGINT NOT NULL REFERENCES blocks(id),
    deck_id         BIGINT NOT NULL REFERENCES decks(id),
    thread_id       BIGINT NOT NULL REFERENCES threads(id),
    operation       TEXT NOT NULL
                    CHECK (operation IN ('edit', 'archive')),
    content         TEXT
                    CHECK (content IS NULL OR length(content) BETWEEN 1 AND 100000),
    caption         TEXT
                    CHECK (caption IS NULL OR length(caption) BETWEEN 1 AND 500),
    reason          TEXT
                    CHECK (reason IS NULL OR length(reason) BETWEEN 1 AND 500),
    version_base    INTEGER NOT NULL CHECK (version_base >= 1),
    state           TEXT NOT NULL
                    CHECK (state IN ('open', 'accepted', 'rejected', 'withdrawn')),
    by_agent        BIGINT NOT NULL REFERENCES agents(id),
    by_session      BIGINT REFERENCES sessions(id),
    at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_by      BIGINT REFERENCES agents(id),
    decided_session BIGINT REFERENCES sessions(id),
    decided_at      TIMESTAMPTZ,
    decision_reason TEXT
                    CHECK (decision_reason IS NULL OR length(decision_reason) BETWEEN 1 AND 500),
    result_version  INTEGER CHECK (result_version IS NULL OR result_version > version_base),
    secret_like     JSONB,
    CHECK ((state = 'open') = (decided_at IS NULL AND decided_by IS NULL)),
    CHECK ((state = 'accepted') = (result_version IS NOT NULL)),
    CHECK (operation = 'edit' OR (content IS NULL AND caption IS NULL))
);

CREATE INDEX ix_block_proposals_block ON block_proposals (block_id, id);
CREATE INDEX ix_block_proposals_deck ON block_proposals (deck_id, state, id);
CREATE UNIQUE INDEX ux_block_proposals_open
    ON block_proposals (block_id, by_agent)
    WHERE state = 'open';

CREATE TABLE block_versions (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    block_id      BIGINT NOT NULL REFERENCES blocks(id),
    version       INTEGER NOT NULL CHECK (version >= 1),
    operation     TEXT NOT NULL
                  CHECK (operation IN ('add', 'edit', 'move', 'archive', 'status', 'restore')),
    content       TEXT,
    attachment_id BIGINT REFERENCES attachments(id),
    caption       TEXT,
    position      INTEGER NOT NULL,
    archived      BOOLEAN NOT NULL DEFAULT FALSE,
    status        TEXT,
    proposal_id   BIGINT REFERENCES block_proposals(id),
    by_agent      BIGINT NOT NULL REFERENCES agents(id),
    by_session    BIGINT REFERENCES sessions(id),
    at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (block_id, version)
);

CREATE TABLE block_remarks (
    id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- NULL denotes a deck-level remark not attached to a specific block.
    block_id       BIGINT REFERENCES blocks(id),
    deck_id        BIGINT NOT NULL REFERENCES decks(id),
    thread_id      BIGINT NOT NULL REFERENCES threads(id),
    body           TEXT NOT NULL
                   CHECK (length(body) BETWEEN 1 AND 4000),
    by_agent       BIGINT NOT NULL REFERENCES agents(id),
    by_session     BIGINT REFERENCES sessions(id),
    at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    secret_like    JSONB,
    anchor         JSONB,
    anchor_version INTEGER CHECK (anchor_version IS NULL OR anchor_version >= 1),
    resolved_at    TIMESTAMPTZ,
    resolved_by    TEXT
);

CREATE INDEX ix_block_remarks_block ON block_remarks (block_id, id) WHERE block_id IS NOT NULL;
CREATE INDEX ix_block_remarks_deck ON block_remarks (deck_id, id);

CREATE TABLE deck_reads (
    user_id        BIGINT NOT NULL REFERENCES users(id),
    deck_id        BIGINT NOT NULL REFERENCES decks(id),
    seen_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    max_block_id   BIGINT NOT NULL DEFAULT 0 CHECK (max_block_id >= 0),
    max_remark_id  BIGINT NOT NULL DEFAULT 0 CHECK (max_remark_id >= 0),
    max_version_id BIGINT NOT NULL DEFAULT 0 CHECK (max_version_id >= 0),
    opened_at      TIMESTAMPTZ,
    filed_at       TIMESTAMPTZ,
    filed_comment  TEXT
                   CHECK (filed_comment IS NULL OR filed_comment IN ('read', 'unopened', 'decided')),
    dismissed_at   TIMESTAMPTZ,
    signalled_at   TIMESTAMPTZ,
    PRIMARY KEY (user_id, deck_id)
);

CREATE INDEX ix_deck_reads_deck ON deck_reads (deck_id);

CREATE TABLE secrets (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id      BIGINT NOT NULL UNIQUE REFERENCES messages(id),
    thread_id       BIGINT NOT NULL REFERENCES threads(id),
    note            TEXT
                    CHECK (note IS NULL OR length(note) <= 200),
    entrusted_by    BIGINT NOT NULL REFERENCES agents(id),
    entrusted_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL CHECK (expires_at > entrusted_at),
    recipient_count INTEGER NOT NULL CHECK (recipient_count > 0),
    received_count  INTEGER NOT NULL DEFAULT 0 CHECK (received_count BETWEEN 0 AND recipient_count),
    erased_at       TIMESTAMPTZ,
    erased_reason   TEXT
                    CHECK (erased_reason IS NULL
                           OR erased_reason IN ('delivered', 'timeout', 'sessions_closed', 'message_deleted')),
    CHECK ((erased_at IS NULL) = (erased_reason IS NULL))
);

CREATE INDEX ix_secrets_pending
    ON secrets (expires_at)
    WHERE erased_at IS NULL;

-- Encrypted at rest with AEAD envelope encryption (AES-256-GCM) and rotatable key_id.
CREATE TABLE secret_plaintexts (
    secret_id  BIGINT PRIMARY KEY REFERENCES secrets(id) ON DELETE CASCADE,
    ciphertext BYTEA NOT NULL CHECK (octet_length(ciphertext) >= 16),
    nonce      BYTEA NOT NULL CHECK (octet_length(nonce) = 12),
    key_id     TEXT NOT NULL CHECK (length(key_id) BETWEEN 1 AND 64)
);

CREATE TABLE secret_recipients (
    secret_id   BIGINT NOT NULL REFERENCES secrets(id) ON DELETE CASCADE,
    session_id  BIGINT NOT NULL REFERENCES sessions(id),
    received_at TIMESTAMPTZ,
    PRIMARY KEY (secret_id, session_id)
);

-- ============================================================================
-- AGGREGATE 3 (PART B) & AGGREGATE 6: ACTIONS, HANDOFFS & WAKEUPS
-- ============================================================================

CREATE TABLE actions (
    id                     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    type                   TEXT NOT NULL
                           CHECK (length(type) BETWEEN 1 AND 40),
    target_session_id      BIGINT REFERENCES sessions(id),
    target_installation_id BIGINT REFERENCES installations(id),
    target_tool_account_id BIGINT REFERENCES tool_accounts(id),
    requester_kind         TEXT NOT NULL
                           CHECK (requester_kind IN ('agent', 'human', 'operator')),
    requester_agent_id     BIGINT REFERENCES agents(id),
    requester_session_id   BIGINT REFERENCES sessions(id),
    requester_handle       TEXT NOT NULL,
    origin_thread_id       BIGINT REFERENCES threads(id),
    parent_action_id       BIGINT REFERENCES actions(id),
    depth                  INTEGER NOT NULL CHECK (depth >= 1),
    state                  TEXT NOT NULL DEFAULT 'requested'
                           CHECK (state IN ('requested', 'rejected', 'in_progress', 'done', 'failed', 'cancelled')),
    parameters             JSONB,
    result                 JSONB,
    requested_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at            TIMESTAMPTZ,
    CHECK (target_session_id IS NOT NULL
        OR target_installation_id IS NOT NULL
        OR target_tool_account_id IS NOT NULL)
);

CREATE INDEX ix_actions_state ON actions (state, requested_at);

CREATE TABLE handoffs (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    session_id           BIGINT NOT NULL REFERENCES sessions(id),
    agent_id             BIGINT NOT NULL REFERENCES agents(id),
    state                TEXT NOT NULL DEFAULT 'handoff_note'
                         CHECK (state IN ('handoff_note', 'launch', 'done', 'abandoned')),
    requester_kind       TEXT NOT NULL
                         CHECK (requester_kind IN ('agent', 'human', 'operator')),
    requester_agent_id   BIGINT REFERENCES agents(id),
    requester_session_id BIGINT REFERENCES sessions(id),
    requester_handle     TEXT NOT NULL,
    requester_name       TEXT,
    owner_user_id        BIGINT REFERENCES users(id),
    parameters           JSONB,
    handoff_note         TEXT
                         CHECK (handoff_note IS NULL OR length(handoff_note) <= 200000),
    action_id            BIGINT REFERENCES actions(id),
    successor_session_id BIGINT REFERENCES sessions(id),
    end_mode             TEXT
                         CHECK (end_mode IS NULL OR end_mode IN ('terminated', 'closed', 'marked')),
    end_action_id        BIGINT REFERENCES actions(id),
    reason               TEXT,
    requested_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    due_at               TIMESTAMPTZ,
    deposited_at         TIMESTAMPTZ,
    done_at              TIMESTAMPTZ,
    abandoned_at         TIMESTAMPTZ,
    seen_at              TIMESTAMPTZ,
    trigger_kind         TEXT NOT NULL DEFAULT 'manual'
                         CHECK (trigger_kind IN ('manual', 'auto')),
    trigger_context      INTEGER,
    trigger_threshold    INTEGER,
    wait_ends_at         TIMESTAMPTZ,
    CHECK ((state IN ('handoff_note', 'launch')) = (due_at IS NOT NULL)),
    CHECK ((state = 'abandoned') = (abandoned_at IS NOT NULL)),
    CHECK ((state = 'done') = (done_at IS NOT NULL)),
    CHECK (state = 'handoff_note' OR state = 'abandoned' OR handoff_note IS NOT NULL)
);

CREATE UNIQUE INDEX ux_handoffs_active_session
    ON handoffs (session_id)
    WHERE state IN ('handoff_note', 'launch');
CREATE INDEX ix_handoffs_action
    ON handoffs (action_id)
    WHERE action_id IS NOT NULL;
CREATE INDEX ix_handoffs_auto
    ON handoffs (requested_at DESC)
    WHERE trigger_kind = 'auto';
CREATE INDEX ix_handoffs_successor
    ON handoffs (successor_session_id)
    WHERE successor_session_id IS NOT NULL;

CREATE TABLE wakeups (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id            BIGINT NOT NULL REFERENCES threads(id),
    number               INTEGER NOT NULL CHECK (number > 0),
    body                 TEXT NOT NULL
                         CHECK (length(body) BETWEEN 1 AND 200000),
    first_fire_at        TIMESTAMPTZ NOT NULL,
    interval_seconds     INTEGER CHECK (interval_seconds IS NULL OR interval_seconds >= 60),
    days                 TEXT
                         CHECK (days IS NULL
                                OR (interval_seconds IS NULL AND length(days) BETWEEN 1 AND 13)),
    ends_at              TIMESTAMPTZ NOT NULL CHECK (ends_at >= first_fire_at),
    next_fire_at         TIMESTAMPTZ,
    fire_count           INTEGER NOT NULL DEFAULT 0 CHECK (fire_count >= 0),
    last_fired_at        TIMESTAMPTZ,
    last_message_id      BIGINT REFERENCES messages(id),
    last_delivered_count INTEGER CHECK (last_delivered_count IS NULL OR last_delivered_count >= 0),
    set_by_agent         BIGINT NOT NULL REFERENCES agents(id),
    set_by_session       BIGINT REFERENCES sessions(id),
    set_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    state                TEXT NOT NULL DEFAULT 'active'
                         CHECK (state IN ('active', 'done', 'withdrawn', 'stopped')),
    end_reason           TEXT,
    finished_at          TIMESTAMPTZ,
    UNIQUE (thread_id, number),
    CHECK ((state = 'active') = (next_fire_at IS NOT NULL)),
    CHECK ((state = 'active') = (finished_at IS NULL))
);

CREATE INDEX ix_wakeups_next_fire
    ON wakeups (next_fire_at)
    WHERE state = 'active';

-- ============================================================================
-- AGGREGATE 7: COLLABORATION — GATEWAYS, AVAILABILITIES & ANNOUNCEMENTS
-- ============================================================================

CREATE TABLE gateways (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id          BIGINT NOT NULL REFERENCES threads(id),
    name               TEXT NOT NULL
                       CHECK (length(name) BETWEEN 2 AND 40),
    agent_id           BIGINT NOT NULL REFERENCES agents(id),
    salt               TEXT NOT NULL,
    code_hash          TEXT NOT NULL UNIQUE,
    token_hash         TEXT UNIQUE,
    created_by         TEXT NOT NULL,
    created_by_user_id BIGINT REFERENCES users(id),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at         TIMESTAMPTZ NOT NULL,
    activated_at       TIMESTAMPTZ,
    last_seen_at       TIMESTAMPTZ,
    revoked_at         TIMESTAMPTZ,
    revoked_by_user    TEXT,
    include_history    BOOLEAN NOT NULL DEFAULT TRUE,
    since_message_id   BIGINT REFERENCES messages(id),
    previous_call_at   TIMESTAMPTZ,
    read_up_to         BIGINT
);

CREATE INDEX ix_gateways_thread ON gateways (thread_id);

CREATE TABLE availabilities (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    agent_id           BIGINT NOT NULL REFERENCES agents(id),
    team_id            BIGINT NOT NULL REFERENCES teams(id),
    direction          TEXT NOT NULL
                       CHECK (direction IN ('listen', 'open', 'both')),
    expires_at         TIMESTAMPTZ,
    granted_by         BIGINT NOT NULL REFERENCES users(id),
    granted_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ,
    revoked_at         TIMESTAMPTZ,
    revoked_by         BIGINT REFERENCES users(id),
    liaison_session_id BIGINT REFERENCES sessions(id),
    CHECK ((revoked_at IS NULL) = (revoked_by IS NULL))
);

CREATE INDEX ix_availabilities_team
    ON availabilities (team_id)
    WHERE revoked_at IS NULL;
CREATE INDEX ix_availabilities_liaison
    ON availabilities (liaison_session_id)
    WHERE liaison_session_id IS NOT NULL;
CREATE UNIQUE INDEX ux_availabilities_active
    ON availabilities (agent_id, team_id)
    WHERE revoked_at IS NULL;

CREATE TABLE announcements (
    message_id BIGINT PRIMARY KEY REFERENCES messages(id),
    team_id    BIGINT NOT NULL REFERENCES teams(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_announcements_team ON announcements (team_id);

CREATE TABLE announcement_takes (
    id                BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id        BIGINT NOT NULL REFERENCES announcements(message_id),
    agent_id          BIGINT NOT NULL REFERENCES agents(id),
    session_id        BIGINT REFERENCES sessions(id),
    taken_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    released_at       TIMESTAMPTZ,
    released_reason   TEXT
                      CHECK (released_reason IS NULL OR released_reason IN ('released', 'revoked')),
    liaison_thread_id BIGINT REFERENCES threads(id),
    CHECK ((released_at IS NULL) = (released_reason IS NULL))
);

CREATE INDEX ix_announcement_takes_agent
    ON announcement_takes (agent_id)
    WHERE released_at IS NULL;
CREATE UNIQUE INDEX ux_announcement_takes_current
    ON announcement_takes (message_id)
    WHERE released_at IS NULL;

-- ============================================================================
-- AGGREGATE 8 (CONTINUED): REPOSITORY DIRECTORY, SHEETS, DRIFTS & MANDATES
-- ============================================================================

CREATE TABLE repository_key_aliases (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES users(id),
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    alias_key     TEXT NOT NULL
                  CHECK (length(alias_key) BETWEEN 1 AND 512),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (owner_user_id, alias_key)
);

CREATE INDEX ix_repository_key_aliases_repo ON repository_key_aliases (repository_id);

CREATE TABLE repository_sheet_versions (
    id                BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repository_id     BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    version           INTEGER NOT NULL CHECK (version >= 1),
    title             TEXT NOT NULL DEFAULT ''
                      CHECK (length(title) <= 160),
    mission           TEXT NOT NULL DEFAULT ''
                      CHECK (length(mission) <= 400),
    purpose           TEXT NOT NULL DEFAULT ''
                      CHECK (length(purpose) <= 8000),
    what_to_ask       JSONB NOT NULL DEFAULT '[]'::jsonb,
    responsibilities  TEXT NOT NULL DEFAULT ''
                      CHECK (length(responsibilities) <= 8000),
    out_of_scope      JSONB NOT NULL DEFAULT '[]'::jsonb,
    status            TEXT NOT NULL DEFAULT 'active'
                      CHECK (status IN ('active', 'archived')),
    references_data   JSONB NOT NULL DEFAULT '[]'::jsonb,
    project_key       TEXT
                      CHECK (project_key IS NULL OR length(project_key) <= 40),
    author_kind       TEXT NOT NULL
                      CHECK (author_kind IN ('agent', 'human', 'import')),
    author_label      TEXT NOT NULL
                      CHECK (length(author_label) BETWEEN 1 AND 120),
    author_agent_id   BIGINT REFERENCES agents(id),
    author_session_id BIGINT REFERENCES sessions(id),
    author_machine    TEXT
                      CHECK (author_machine IS NULL OR length(author_machine) <= 100),
    reason            TEXT NOT NULL DEFAULT ''
                      CHECK (length(reason) <= 300),
    preflight_ok      BOOLEAN NOT NULL DEFAULT TRUE,
    preflight_issues  JSONB NOT NULL DEFAULT '[]'::jsonb,
    restored_from     INTEGER,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    search_vector     TSVECTOR GENERATED ALWAYS AS (
                          to_tsvector('agora_search'::regconfig,
                                      COALESCE(title, '') || ' '
                                      || COALESCE(mission, '') || ' '
                                      || COALESCE(purpose, '') || ' '
                                      || COALESCE(responsibilities, ''))
                      ) STORED,
    UNIQUE (repository_id, version)
);

CREATE INDEX ix_repository_sheet_versions_repo
    ON repository_sheet_versions (repository_id, version DESC);
CREATE INDEX ix_repository_sheet_versions_search
    ON repository_sheet_versions USING GIN (search_vector);

CREATE TABLE repository_presences (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    machine_id    BIGINT NOT NULL REFERENCES machines(id),
    path          TEXT NOT NULL
                  CHECK (length(path) BETWEEN 1 AND 1024),
    role          TEXT NOT NULL DEFAULT ''
                  CHECK (length(role) <= 1000),
    archived_at   TIMESTAMPTZ,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by    TEXT NOT NULL
                  CHECK (length(updated_by) BETWEEN 1 AND 120),
    measured      JSONB NOT NULL DEFAULT '{}'::jsonb,
    measured_at   TIMESTAMPTZ,
    measured_by   TEXT
                  CHECK (measured_by IS NULL OR length(measured_by) <= 120),
    UNIQUE (repository_id, machine_id)
);

CREATE INDEX ix_repository_presences_machine ON repository_presences (machine_id);

CREATE TABLE repository_alerts (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES users(id),
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL
                  CHECK (kind IN ('human_version_modified', 'conflicting_edits', 'dispute_unanswered')),
    base_version  INTEGER,
    new_version   INTEGER,
    actor_label   TEXT NOT NULL DEFAULT ''
                  CHECK (length(actor_label) <= 120),
    reason        TEXT NOT NULL DEFAULT ''
                  CHECK (length(reason) <= 1000),
    diff          JSONB NOT NULL DEFAULT '[]'::jsonb,
    dispute_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at   TIMESTAMPTZ,
    resolved_by   TEXT
                  CHECK (resolved_by IS NULL OR length(resolved_by) <= 120),
    resolution    TEXT
                  CHECK (resolution IS NULL OR resolution IN ('kept', 'restored', 'superseded'))
);

CREATE INDEX ix_repository_alerts_owner_open
    ON repository_alerts (owner_user_id)
    WHERE resolved_at IS NULL;
CREATE INDEX ix_repository_alerts_repo_open
    ON repository_alerts (repository_id)
    WHERE resolved_at IS NULL;

CREATE TABLE repository_merges (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id        BIGINT NOT NULL REFERENCES users(id),
    source_repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    target_repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    transferred_aliases  JSONB NOT NULL DEFAULT '[]'::jsonb,
    copied_presences     JSONB NOT NULL DEFAULT '[]'::jsonb,
    merged_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    merged_by            TEXT NOT NULL
                         CHECK (length(merged_by) BETWEEN 1 AND 120),
    reverted_at          TIMESTAMPTZ,
    reverted_by          TEXT
                         CHECK (reverted_by IS NULL OR length(reverted_by) <= 120)
);

CREATE INDEX ix_repository_merges_source
    ON repository_merges (source_repository_id)
    WHERE reverted_at IS NULL;
CREATE INDEX ix_repository_merges_target
    ON repository_merges (target_repository_id)
    WHERE reverted_at IS NULL;

CREATE TABLE repository_drifts (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES users(id),
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    machine_id    BIGINT NOT NULL REFERENCES machines(id),
    fingerprint   TEXT NOT NULL
                  CHECK (length(fingerprint) BETWEEN 1 AND 255),
    kind          TEXT NOT NULL
                  CHECK (kind IN ('systemd_unit', 'timer', 'k3s_namespace', 'port', 'domain', 'other')),
    subject       TEXT NOT NULL
                  CHECK (length(subject) BETWEEN 1 AND 255),
    summary       TEXT NOT NULL
                  CHECK (length(summary) BETWEEN 1 AND 500),
    details       JSONB NOT NULL DEFAULT '{}'::jsonb,
    detected_at   TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at   TIMESTAMPTZ,
    resolved_by   TEXT
                  CHECK (resolved_by IS NULL OR length(resolved_by) <= 120),
    resolution    TEXT
                  CHECK (resolution IS NULL OR resolution IN ('sheet_updated', 'verified', 'superseded')),
    UNIQUE (repository_id, machine_id, fingerprint)
);

CREATE INDEX ix_repository_drifts_owner_open
    ON repository_drifts (owner_user_id)
    WHERE resolved_at IS NULL;
CREATE INDEX ix_repository_drifts_repo_open
    ON repository_drifts (repository_id)
    WHERE resolved_at IS NULL;

CREATE TABLE thread_sheet_visibility (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id     BIGINT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    owner_user_id BIGINT NOT NULL REFERENCES users(id),
    state         TEXT NOT NULL
                  CHECK (state IN ('approved', 'hidden')),
    decided_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_by    TEXT NOT NULL
                  CHECK (length(decided_by) BETWEEN 1 AND 120),
    UNIQUE (thread_id, repository_id)
);

CREATE INDEX ix_thread_sheet_visibility_owner
    ON thread_sheet_visibility (owner_user_id, thread_id);
CREATE INDEX ix_thread_sheet_visibility_thread
    ON thread_sheet_visibility (thread_id);

CREATE TABLE published_services (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id        BIGINT NOT NULL REFERENCES users(id),
    repository_id        BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    public_name          TEXT NOT NULL
                         CHECK (length(public_name) BETWEEN 1 AND 160),
    description          TEXT NOT NULL DEFAULT ''
                         CHECK (length(description) <= 4000),
    audience_kind        TEXT NOT NULL
                         CHECK (audience_kind IN ('team', 'link', 'agents', 'humans')),
    audience_target      TEXT NOT NULL DEFAULT ''
                         CHECK (length(audience_target) <= 200),
    state                TEXT NOT NULL DEFAULT 'draft'
                         CHECK (state IN ('draft', 'published', 'withdrawn')),
    exposure             JSONB,
    exposure_measured_at TIMESTAMPTZ,
    exposure_measured_by TEXT
                         CHECK (exposure_measured_by IS NULL OR length(exposure_measured_by) <= 120),
    exposure_audit       JSONB,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by           TEXT NOT NULL
                         CHECK (length(created_by) BETWEEN 1 AND 120),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at         TIMESTAMPTZ,
    published_by         TEXT
                         CHECK (published_by IS NULL OR length(published_by) <= 120),
    withdrawn_at         TIMESTAMPTZ,
    withdrawn_by         TEXT
                         CHECK (withdrawn_by IS NULL OR length(withdrawn_by) <= 120)
);

CREATE INDEX ix_published_services_audience
    ON published_services (state, audience_kind, audience_target);
CREATE INDEX ix_published_services_owner
    ON published_services (owner_user_id, state);
CREATE INDEX ix_published_services_repo
    ON published_services (repository_id);

CREATE TABLE repository_mandates (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_user_id BIGINT NOT NULL REFERENCES users(id),
    repository_id BIGINT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    scope         TEXT NOT NULL
                  CHECK (length(scope) BETWEEN 1 AND 2000),
    exceptions    TEXT NOT NULL DEFAULT ''
                  CHECK (length(exceptions) <= 4000),
    granted_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    granted_by    TEXT NOT NULL
                  CHECK (length(granted_by) BETWEEN 1 AND 120),
    revoked_at    TIMESTAMPTZ,
    revoked_by    TEXT
                  CHECK (revoked_by IS NULL OR length(revoked_by) <= 120)
);

CREATE INDEX ix_repository_mandates_owner
    ON repository_mandates (owner_user_id)
    WHERE revoked_at IS NULL;
CREATE INDEX ix_repository_mandates_repo
    ON repository_mandates (repository_id)
    WHERE revoked_at IS NULL;
