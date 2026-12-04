"""The people schema (glossary §1): creation SQL only, without logic (pattern of
`db/identities/schema.py`).

New tables, in English (glossary names):
- `platform_settings`: installation settings (key, value), empty at creation;
- `users`: a person who has an account (unique `login`), platform admin or not,
  active or suspended;
- `organizations`, `memberships` (role `owner|admin|member|guest`);
- `teams` (a single `is_default` per organization), `team_members`;
- `audit_log`: who, on behalf of whom, what, when. The table only: each part
  writes its actions there.

One statement per element (pattern of `PRESETS_SQL`): migration v32 -> v33 runs
them one by one in ITS transaction, a new database receives them in the full
script (`db/schema.py`, v33 block).
"""

SQL = (
    """CREATE TABLE platform_settings (
    key        TEXT PRIMARY KEY CHECK (length(key) BETWEEN 1 AND 60),
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
) STRICT, WITHOUT ROWID""",
    """CREATE TABLE users (
    id             INTEGER PRIMARY KEY,
    login          TEXT NOT NULL UNIQUE CHECK (length(login) BETWEEN 2 AND 63),
    display_name   TEXT NOT NULL CHECK (length(display_name) BETWEEN 1 AND 100),
    platform_admin INTEGER NOT NULL DEFAULT 0 CHECK (platform_admin IN (0,1)),
    state          TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active','suspended')),
    created_at     TEXT NOT NULL
) STRICT""",
    """CREATE TABLE organizations (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 100),
    state      TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active','suspended')),
    created_at TEXT NOT NULL
) STRICT""",
    """CREATE TABLE memberships (
    organization_id INTEGER NOT NULL REFERENCES organizations(id),
    user_id         INTEGER NOT NULL REFERENCES users(id),
    role            TEXT NOT NULL CHECK (role IN ('owner','admin','member','guest')),
    created_at      TEXT NOT NULL,
    PRIMARY KEY (organization_id, user_id)
) STRICT, WITHOUT ROWID""",
    "CREATE INDEX ix_memberships_user ON memberships(user_id)",
    """CREATE TABLE teams (
    id              INTEGER PRIMARY KEY,
    organization_id INTEGER NOT NULL REFERENCES organizations(id),
    name            TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    is_default      INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0,1)),
    created_at      TEXT NOT NULL,
    UNIQUE (organization_id, name)
) STRICT""",
    "CREATE UNIQUE INDEX ux_teams_default ON teams(organization_id) WHERE is_default = 1",
    """CREATE TABLE team_members (
    team_id    INTEGER NOT NULL REFERENCES teams(id),
    user_id    INTEGER NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL,
    PRIMARY KEY (team_id, user_id)
) STRICT, WITHOUT ROWID""",
    "CREATE INDEX ix_team_members_user ON team_members(user_id)",
    # `actor_kind` says who performed the action: a user, an agent (and its
    # session), a service account (today's operator token) or the system;
    # `on_behalf_of_user_id`, in whose name (rule 8: an agent always acts in
    # its owner's name).
    """CREATE TABLE audit_log (
    id                   INTEGER PRIMARY KEY,
    at                   TEXT NOT NULL,
    actor_kind           TEXT NOT NULL CHECK (actor_kind IN ('user','agent','service','system')),
    actor_user_id        INTEGER REFERENCES users(id),
    actor_agent_id       INTEGER REFERENCES agents(id),
    actor_session_id     INTEGER REFERENCES sessions(id),
    on_behalf_of_user_id INTEGER REFERENCES users(id),
    action               TEXT NOT NULL CHECK (length(action) BETWEEN 1 AND 80),
    object_type          TEXT CHECK (object_type IS NULL OR length(object_type) BETWEEN 1 AND 40),
    object_id            INTEGER,
    details              TEXT CHECK (details IS NULL OR json_valid(details)),
    CHECK (actor_kind <> 'user' OR actor_user_id IS NOT NULL),
    CHECK (actor_kind <> 'agent' OR actor_agent_id IS NOT NULL)
) STRICT""",
    "CREATE INDEX ix_audit_log_behalf ON audit_log(on_behalf_of_user_id, at)",
)

TABLES = ("platform_settings", "users", "organizations", "memberships", "teams",
          "team_members", "audit_log")

# (v34) Per-user sign-in.
# - `auth_factors`: what proves one is the user. Only the "code" factor exists
#   (passkeys and recovery codes: later); `data` carries its salt and scrypt
#   fingerprint (JSON: algo, n, r, p, salt, hash), never the code. A single
#   code per user.
# - `ui_sessions`: an interface session. The browser holds the cookie, the
#   database only keeps its sha-256 fingerprint; the session is that of ONE
#   user, until `expires_at` (format of `clock`).
# - `owner_user_id` on `installation_codes` and `enrollments`: the user who
#   creates the code or approves the enrollment, to whom the machine will
#   belong (NULL for rows from before v34: the rule of the single admin).
SQL_V34 = (
    """CREATE TABLE auth_factors (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id),
    kind       TEXT NOT NULL CHECK (kind IN ('code')),
    data       TEXT NOT NULL CHECK (json_valid(data)),
    created_at TEXT NOT NULL
) STRICT""",
    "CREATE UNIQUE INDEX ux_auth_factors_code ON auth_factors(user_id) WHERE kind = 'code'",
    """CREATE TABLE ui_sessions (
    token_hash TEXT PRIMARY KEY CHECK (length(token_hash) = 64),
    user_id    INTEGER NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
) STRICT, WITHOUT ROWID""",
    "CREATE INDEX ix_ui_sessions_user ON ui_sessions(user_id)",
    "ALTER TABLE installation_codes ADD COLUMN owner_user_id INTEGER REFERENCES users(id)",
    "ALTER TABLE enrollments ADD COLUMN owner_user_id INTEGER REFERENCES users(id)",
)

TABLES_V34 = ("auth_factors", "ui_sessions")

# (v37) Invitations into an organization.
# - `code_hash`: the sha-256 fingerprint of the code (80 random bits,
#   `domain/personnes.nouveau_code`), never the code: it is shown only once, to
#   whoever invites, and written nowhere;
# - `organization_id` (the row's scope), `team_id` (optional: one more team
#   than the default one), `role` given at arrival, `label` (for whom, in
#   plaintext, chosen by whoever invites);
# - single use: `used_at` and `used_by_user_id` together; `revoked_at` when
#   whoever created it withdraws it; `expires_at` (format of `clock`).
SQL_V37 = (
    """CREATE TABLE invitations (
    id                 INTEGER PRIMARY KEY,
    code_hash          TEXT NOT NULL UNIQUE CHECK (length(code_hash) = 64),
    organization_id    INTEGER NOT NULL REFERENCES organizations(id),
    team_id            INTEGER REFERENCES teams(id),
    role               TEXT NOT NULL CHECK (role IN ('owner','admin','member','guest')),
    label              TEXT CHECK (label IS NULL OR length(label) BETWEEN 1 AND 100),
    created_by_user_id INTEGER NOT NULL REFERENCES users(id),
    created_at         TEXT NOT NULL,
    expires_at         TEXT NOT NULL,
    used_at            TEXT,
    used_by_user_id    INTEGER REFERENCES users(id),
    revoked_at         TEXT,
    CHECK ((used_at IS NULL) = (used_by_user_id IS NULL)),
    CHECK (used_at IS NULL OR revoked_at IS NULL)
) STRICT""",
    "CREATE INDEX ix_invitations_org ON invitations(organization_id, created_at)",
)

TABLES_V37 = ("invitations",)

# (v48) Agora exposed over public HTTPS.
# - `ui_logins`: the journal of interface sign-ins, successful and failed:
#   time, real IP (the one passed on by the local proxy), origin (`lan` or
#   `public`), browser (bounded to 200), designated account (NULL when the
#   attempt designates none). `ip_nouvelle`: successful sign-in from an IP
#   never seen for this user, the "For You" alert until `vu_at`. Never the code
#   nor the cookie.
# - `ui_login_limits`: the counters of the attempt limit (key `ip:<ip>`,
#   `instance` or `login:<identifier>`); a restart lifts nothing any more.
# - `ui_sessions.code_court`: the session was opened with a code from before
#   the 8-character rule; the interface invites to set a new one.
SQL_V48 = (
    """CREATE TABLE ui_logins (
    id          INTEGER PRIMARY KEY,
    at          TEXT NOT NULL,
    ok          INTEGER NOT NULL CHECK (ok IN (0, 1)),
    user_id     INTEGER REFERENCES users(id),
    ip          TEXT NOT NULL CHECK (length(ip) BETWEEN 1 AND 64),
    origine     TEXT NOT NULL CHECK (origine IN ('lan', 'public')),
    navigateur  TEXT NOT NULL DEFAULT '' CHECK (length(navigateur) <= 200),
    ip_nouvelle INTEGER NOT NULL DEFAULT 0 CHECK (ip_nouvelle IN (0, 1)),
    vu_at       TEXT,
    CHECK (ok = 1 OR ip_nouvelle = 0),
    CHECK (ok = 0 OR user_id IS NOT NULL)
) STRICT""",
    "CREATE INDEX ix_ui_logins_at ON ui_logins(at)",
    "CREATE INDEX ix_ui_logins_user_ip ON ui_logins(user_id, ip) WHERE ok = 1",
    """CREATE TABLE ui_login_limits (
    cle        TEXT PRIMARY KEY CHECK (length(cle) BETWEEN 1 AND 80),
    echecs     INTEGER NOT NULL CHECK (echecs >= 0),
    verrous    INTEGER NOT NULL CHECK (verrous >= 0),
    jusqu_a    REAL NOT NULL,
    updated_at TEXT NOT NULL
) STRICT, WITHOUT ROWID""",
    "ALTER TABLE ui_sessions ADD COLUMN code_court INTEGER NOT NULL DEFAULT 0 "
    "CHECK (code_court IN (0, 1))",
)

TABLES_V48 = ("ui_logins", "ui_login_limits")

# (v92) The e-mail address, identifier of every user (declared, without
# sending; `domain/personnes.email_valide`).
# - `users.email`: lowercase, unique case-insensitively (`ux_users_email`). The
#   column arrives nullable: the earlier account has no address and the
#   migration does not invent one (`admin utilisateur --login X --email Y` sets
#   it). The obligation holds through two triggers rather than NOT NULL (which
#   would require rebuilding `users`, referenced by so many tables): every NEW
#   account carries an address (`tr_users_email_requise`), and a set address
#   can no longer be removed (`tr_users_email_gardee`): once that of the
#   earlier account is set, every account has one, forever. A future rebuild of
#   `users` must set these triggers again (or make the column NOT NULL if no
#   row is empty any more).
# - `invitations.email`: the address an invitation targets; arrival copies it
#   into the new account. NULL for earlier rows (there are none in production);
#   the service requires it for any new invitation.
_CHECK_EMAIL = ("email IS NULL OR (length(email) BETWEEN 3 AND 254 "
                "AND email = lower(email) AND instr(email, '@') > 1)")

SQL_V92 = (
    f"ALTER TABLE users ADD COLUMN email TEXT CHECK ({_CHECK_EMAIL})",
    "CREATE UNIQUE INDEX ux_users_email ON users(lower(email)) WHERE email IS NOT NULL",
    """CREATE TRIGGER tr_users_email_requise BEFORE INSERT ON users
WHEN NEW.email IS NULL
BEGIN
    SELECT RAISE(ABORT, 'users.email requise : tout nouveau compte a une adresse');
END""",
    """CREATE TRIGGER tr_users_email_gardee BEFORE UPDATE OF email ON users
WHEN OLD.email IS NOT NULL AND NEW.email IS NULL
BEGIN
    SELECT RAISE(ABORT, 'users.email ne se retire pas une fois posee');
END""",
    f"ALTER TABLE invitations ADD COLUMN email TEXT CHECK ({_CHECK_EMAIL})",
)

TRIGGERS_V92 = ("tr_users_email_requise", "tr_users_email_gardee")

# (v93) Passkeys, in addition to the code (`domain/passkeys.py`).
# - `auth_factors` rebuilt (the CHECK of `kind` changes): `kind` admits
#   `passkey`; `label` (the chosen name, "Chrome Windows"), `credential_id`
#   (base64url, unique, present for a passkey and for it only) and
#   `last_used_at`. The "code" factor is copied as is (same id, same `data`):
#   nobody is signed out. `data` of a passkey: its public key and counter
#   (`domain/passkeys.donnees_passkey`).
# - `ui_logins.methode`: `code` or `passkey`, how the sign-in was attempted
#   (`code` for all earlier rows).
# - `ui_factor_alerts`: a sign-in means added or removed, the "For You" alert
#   until `vu_at` (pattern of `ui_logins.ip_nouvelle`).
SQL_V93_FACTORS = (
    """CREATE TABLE auth_factors_v93 (
    id            INTEGER PRIMARY KEY,
    user_id       INTEGER NOT NULL REFERENCES users(id),
    kind          TEXT NOT NULL CHECK (kind IN ('code', 'passkey')),
    data          TEXT NOT NULL CHECK (json_valid(data)),
    created_at    TEXT NOT NULL,
    label         TEXT CHECK (label IS NULL OR length(label) BETWEEN 1 AND 60),
    credential_id TEXT CHECK (credential_id IS NULL OR length(credential_id) BETWEEN 1 AND 1400),
    last_used_at  TEXT,
    CHECK ((kind = 'passkey') = (credential_id IS NOT NULL))
) STRICT""",
    "INSERT INTO auth_factors_v93 (id, user_id, kind, data, created_at) "
    "SELECT id, user_id, kind, data, created_at FROM auth_factors",
    "DROP TABLE auth_factors",
    "ALTER TABLE auth_factors_v93 RENAME TO auth_factors",
    "CREATE UNIQUE INDEX ux_auth_factors_code ON auth_factors(user_id) WHERE kind = 'code'",
    "CREATE UNIQUE INDEX ux_auth_factors_credential ON auth_factors(credential_id) "
    "WHERE credential_id IS NOT NULL",
    "CREATE INDEX ix_auth_factors_user ON auth_factors(user_id)",
)

SQL_V93 = SQL_V93_FACTORS + (
    "ALTER TABLE ui_logins ADD COLUMN methode TEXT NOT NULL DEFAULT 'code' "
    "CHECK (methode IN ('code', 'passkey'))",
    """CREATE TABLE ui_factor_alerts (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id),
    at         TEXT NOT NULL,
    action     TEXT NOT NULL CHECK (action IN ('ajout', 'retrait')),
    kind       TEXT NOT NULL CHECK (kind IN ('code', 'passkey')),
    label      TEXT CHECK (label IS NULL OR length(label) BETWEEN 1 AND 60),
    ip         TEXT NOT NULL CHECK (length(ip) BETWEEN 1 AND 64),
    origine    TEXT NOT NULL CHECK (origine IN ('lan', 'public')),
    navigateur TEXT NOT NULL DEFAULT '' CHECK (length(navigateur) <= 200),
    vu_at      TEXT
) STRICT""",
    "CREATE INDEX ix_ui_factor_alerts_user ON ui_factor_alerts(user_id) WHERE vu_at IS NULL",
)
