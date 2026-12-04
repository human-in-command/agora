"""The identity schema: `agents`, `sessions` (§1.2 of the design).

Split out of `db/identities.py` (split by responsibility): this module only
carries the creation SQL, without logic.

`wake_mode` no longer knows `fin_de_tour` or `api` (modes of the old world, 0
rows in the database): migration v27 -> v28, block in `db/schema.py` (the
`sessions` table is rebuilt: SQLite does not modify a CHECK in place).

`agents` below is the v32 shape; v33 (block `_AGENTS_V33` of `db/schema.py`,
also run on a new database) adds `user_id` (CHECK: human type <=> non-NULL
`user_id`) and removes `broadcast_subscribed`.
"""

# The 4-field identity [vision]: machine (taken from the token), type, name,
# repository ('aucun' explicit). A name designates a single identity on a
# machine: the handle name@machine is unambiguous.
SCHEMA = """
CREATE TABLE agents (
    id                   INTEGER PRIMARY KEY,
    machine_id           INTEGER NOT NULL REFERENCES machines(id),
    agent_type           TEXT NOT NULL,
    name                 TEXT NOT NULL CHECK (length(name) BETWEEN 2 AND 63),
    repo                 TEXT NOT NULL,
    created_at           TEXT NOT NULL,
    last_seen_at         TEXT NOT NULL,
    broadcast_subscribed INTEGER NOT NULL DEFAULT 1 CHECK (broadcast_subscribed IN (0,1)),
    UNIQUE (machine_id, name)
) STRICT;

-- Une session = une instance vivante d'un agent. Curseurs et pouls vivent ici.
-- `code` : code court lisible, unique sur toute la base, jamais
-- reutilise ; `role` : ce sur quoi la session travaille, facultatif.
CREATE TABLE sessions (
    id               INTEGER PRIMARY KEY,
    agent_id         INTEGER NOT NULL REFERENCES agents(id),
    code             TEXT NOT NULL CHECK (length(code) = 5),
    role             TEXT CHECK (role IS NULL OR length(role) BETWEEN 1 AND 60),
    session_key      TEXT,
    adapter          TEXT NOT NULL,
    wake_mode        TEXT NOT NULL CHECK (wake_mode IN ('poussee','sondage')),
    started_at       TEXT NOT NULL,
    last_seen_at     TEXT NOT NULL,
    ended_at         TEXT,
    end_reason       TEXT CHECK (end_reason IN ('relancee','detachee','expiree','jeton_revoque')),
    relaunch_of      INTEGER REFERENCES sessions(id),
    relaunch_state   TEXT NOT NULL DEFAULT 'sans_objet'
                     CHECK (relaunch_state IN ('sans_objet','question','relance','parallele')),
    inbox_msg_cursor INTEGER NOT NULL DEFAULT 0,
    inbox_bc_cursor  INTEGER NOT NULL DEFAULT 0,
    last_pulse_at    TEXT,
    pulse_state      TEXT CHECK (pulse_state IN ('vivant_inactif','vivant_occupe')),
    waiting_until    TEXT,
    -- pause de la poussee. NULL : a l'ecoute ; posee, la boite
    -- ne sert plus rien (les messages s'accumulent, rien n'est accuse), et le
    -- hook la leve au prochain demarrage de session (declaration push_paused false).
    push_paused_at   TEXT,
    last_read_at     TEXT,
    pid              INTEGER,
    cwd              TEXT,
    -- presence declaree par la session (un etat du moment, pas
    -- transmis a la relance). NULL tant qu'elle ne l'a pas dite. Colonnes
    -- ajoutees en fin de table : une base migree (ALTER) a la meme forme.
    presence         TEXT CHECK (presence IS NULL OR presence IN ('disponible','occupee','absente')),
    presence_note    TEXT CHECK (presence_note IS NULL OR length(presence_note) BETWEEN 1 AND 120),
    presence_at      TEXT,
    CHECK ((ended_at IS NULL) = (end_reason IS NULL))
) STRICT;
CREATE UNIQUE INDEX ux_sessions_code ON sessions(code);
CREATE UNIQUE INDEX ux_sessions_cle_ouverte ON sessions(agent_id, session_key)
    WHERE session_key IS NOT NULL AND ended_at IS NULL;
CREATE INDEX ix_sessions_agent ON sessions(agent_id, ended_at);
"""

PRESENCE_NOTE_MAX = 120
