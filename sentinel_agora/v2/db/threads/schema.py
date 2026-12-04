"""The thread schema: `threads`, `thread_participants`, `mandate_transfers`,
`decisions`, `thread_steps` (§1.3 of the design).

Split out of `db/threads.py` (split by responsibility): this module only
carries the creation SQL, without logic.
"""

# reads_from = 0: the whole history; otherwise the id of the first visible
# message.
PARTICIPANTS_SQL = """
-- NULL = participant au niveau agent (toutes ses sessions comptent comme
-- lui, comportement historique) ; une valeur = participant au niveau
-- session (seule CETTE session compte).
-- Table a rowid (pas WITHOUT ROWID) : dans une telle table toute colonne de
-- la cle primaire est NOT NULL implicite, et `session_id` NULL doit rester
-- possible. L'idempotence de l'ancienne cle (thread_id, agent_id) revient
-- par l'index unique sur expression : COALESCE ramene le NULL du cas
-- « niveau agent » a 0, qui n'existe pas comme id de session.
CREATE TABLE thread_participants (
    id         INTEGER PRIMARY KEY,
    thread_id  INTEGER NOT NULL REFERENCES threads(id),
    agent_id   INTEGER NOT NULL REFERENCES agents(id),
    session_id INTEGER REFERENCES sessions(id),
    role       TEXT NOT NULL CHECK (role IN ('createur','membre')),
    joined_at  TEXT NOT NULL,
    added_by   INTEGER REFERENCES agents(id),
    reads_from INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE UNIQUE INDEX ux_participants_scope
    ON thread_participants(thread_id, agent_id, COALESCE(session_id, 0));
CREATE INDEX ix_participants_agent ON thread_participants(agent_id, thread_id);
"""

# The thread steps, in the order they were set. The invariant "at most one step
# en_cours per thread" holds in the database: partial unique index on the
# thread, limited to `en_cours` rows. A second en_cours row, by whatever path,
# is refused by SQLite itself; the mutations below finish the previous one
# INSIDE the transaction, and therefore never hit the index head-on. One
# statement per line: the migration runs them one by one in ITS transaction
# (executescript would close an open one), a new database receives them in the
# full script.
THREAD_STEPS_SQL = (
    """CREATE TABLE IF NOT EXISTS thread_steps (
    id        INTEGER PRIMARY KEY,
    thread_id INTEGER NOT NULL REFERENCES threads(id),
    texte     TEXT NOT NULL CHECK (length(texte) BETWEEN 1 AND 300),
    statut    TEXT NOT NULL DEFAULT 'a_discuter'
              CHECK (statut IN ('a_discuter','en_cours','termine')),
    posee_a   TEXT NOT NULL,
    posee_par INTEGER NOT NULL REFERENCES agents(id),
    statut_a  TEXT,
    maj_a     TEXT NOT NULL
) STRICT""",
    "CREATE INDEX IF NOT EXISTS ix_steps_fil ON thread_steps(thread_id, id)",
    "CREATE UNIQUE INDEX IF NOT EXISTS ux_steps_encours "
    "ON thread_steps(thread_id) WHERE statut = 'en_cours'",
)

# partial index of the column added in v15 (handover at relaunch, `UPDATE ...
# WHERE mandate_session = ?`).
MANDATE_SESSION_INDEX = ("CREATE INDEX ix_threads_mandate_session ON threads(mandate_session) "
                         "WHERE mandate_session IS NOT NULL")

SCHEMA = """
CREATE TABLE threads (
    id               INTEGER PRIMARY KEY,
    type             TEXT NOT NULL CHECK (type IN ('ferme','broadcast')),
    subject          TEXT NOT NULL CHECK (length(subject) BETWEEN 3 AND 200),
    created_by       INTEGER NOT NULL REFERENCES agents(id),
    created_session  INTEGER REFERENCES sessions(id),
    created_at       TEXT NOT NULL,
    state            TEXT NOT NULL DEFAULT 'ouvert' CHECK (state IN ('ouvert','ferme','archive')),
    closed_at        TEXT,
    closed_by        INTEGER REFERENCES agents(id),
    -- 'operateur' — ferme par l'operateur (l'interface ou le
    -- jeton d'une machine, jamais un agent) ; `closed_by` est alors NULL.
    closed_reason    TEXT CHECK (closed_reason IN ('volontaire','froid','operateur')),
    conclusion       TEXT,
    reopened_at      TEXT,
    archived_at      TEXT,
    last_message_id  INTEGER,
    last_activity_at TEXT NOT NULL,
    mandate_mode     TEXT NOT NULL DEFAULT 'flottant' CHECK (mandate_mode IN ('flottant','fixe')),
    mandate_holder   INTEGER REFERENCES agents(id),
    mandate_since    TEXT,
    refers_to        INTEGER REFERENCES threads(id),
    louis_quote      TEXT,
    -- le but du fil, une phrase longue (NULL : pas encore pose).
    goal             TEXT CHECK (goal IS NULL OR length(goal) BETWEEN 1 AND 300),
    -- la session qui tient le mandat (NULL : l'agent entier,
    -- les mandats d'avant la v15 ; ou pas de titulaire).
    mandate_session  INTEGER REFERENCES sessions(id),
    CHECK (state <> 'ouvert' OR closed_at IS NULL),
    CHECK (closed_reason IS NOT 'volontaire' OR conclusion IS NOT NULL),
    CHECK (type <> 'broadcast' OR louis_quote IS NOT NULL),
    CHECK (mandate_mode <> 'fixe' OR mandate_holder IS NOT NULL)
) STRICT;
CREATE INDEX ix_threads_etat ON threads(state, last_activity_at);
""" + MANDATE_SESSION_INDEX + ";\n" + PARTICIPANTS_SQL + """

CREATE TABLE mandate_transfers (
    id             INTEGER PRIMARY KEY,
    thread_id      INTEGER NOT NULL REFERENCES threads(id),
    from_agent     INTEGER REFERENCES agents(id),
    to_agent       INTEGER NOT NULL REFERENCES agents(id),
    louis_spoke_at TEXT NOT NULL,
    line           TEXT NOT NULL CHECK (length(line) <= 200),
    session_id     INTEGER REFERENCES sessions(id),
    at             TEXT NOT NULL
) STRICT;
CREATE INDEX ix_transfers_fil ON mandate_transfers(thread_id, id);

CREATE TABLE decisions (
    id            INTEGER PRIMARY KEY,
    thread_id     INTEGER NOT NULL REFERENCES threads(id),
    kind          TEXT NOT NULL CHECK (kind IN ('decision','mandat','renommage','fermeture','reouverture')),
    text          TEXT NOT NULL CHECK (length(text) <= 500),
    said_by_louis INTEGER NOT NULL DEFAULT 0 CHECK (said_by_louis IN (0,1)),
    author_agent  INTEGER REFERENCES agents(id),
    session_id    INTEGER REFERENCES sessions(id),
    message_id    INTEGER REFERENCES messages(id),
    created_at    TEXT NOT NULL,
    CHECK (said_by_louis = 0 OR author_agent IS NOT NULL)
) STRICT;
CREATE INDEX ix_decisions_fil ON decisions(thread_id, id);
""" + "".join(stmt + ";\n" for stmt in THREAD_STEPS_SQL)

# (v41) The visibility of a team thread: `team` (the whole team, the default:
# all earlier threads), `participants` (the 1-1 thread between liaisons: its
# participants and the owners of their agents, rule 12). A personal thread
# stays `team`: it has no team to hide from. A column via ALTER, no rebuild.
SQL_V41 = (
    "ALTER TABLE threads ADD COLUMN team_visibility TEXT NOT NULL DEFAULT 'team' "
    "CHECK (team_visibility IN ('team','participants') "
    "AND (team_visibility = 'team' OR scope = 'team'))",
)

# (v75) A thread's access: `libre` (free: any agent of the owner account joins
# it on its own) or `invitation` (the previous system). The COLUMN default is
# `invitation`: all earlier threads stay in it; it is creation that sets
# `libre` (`domain/access.initial`), except for a team thread. A column via
# ALTER, no rebuild.
SQL_V75 = (
    "ALTER TABLE threads ADD COLUMN acces TEXT NOT NULL DEFAULT 'invitation' "
    "CHECK (acces IN ('libre','invitation'))",
)

# (v85) The creator outside the thread: a thread opened "without me" (`POST
# /v2/threads` `sans_moi: true`, `agora ouvrir --sans-moi`): the creator never
# enters it, but keeps through `created_by`/`created_session` the right to
# close (`_commun.genres_de`). 0 for all earlier threads: a creator who left or
# was removed through the interface no longer carries creation: the "creator"
# kind without participation only returns to the one who never entered. A
# column via ALTER, no rebuild.
SQL_V85 = (
    "ALTER TABLE threads ADD COLUMN creator_absent INTEGER NOT NULL DEFAULT 0 "
    "CHECK (creator_absent IN (0,1))",
)

# (v88) WHO, among the thread's humans, said a decision "said by the human":
# the agent of their human row (`agents.agent_type = 'humain'`). NULL: a
# decision not said by a human, or said earlier without a human we can name. A
# column via ALTER, no rebuild; only set with `said_by_human = 1`.
SQL_V88 = (
    "ALTER TABLE decisions ADD COLUMN said_by_agent INTEGER REFERENCES agents(id) "
    "CHECK (said_by_agent IS NULL OR said_by_human = 1)",
)
