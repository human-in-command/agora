"""The schema of this package: delivery trail (`breadcrumbs`) and per-thread
receipts (`thread_receipts`); mute (`thread_mutes`) until v53. See
`db/delivery/__init__.py` for the overview of the package.

`thread_receipts.mode` no longer knows `fin_de_tour` or `api`: migration v27 ->
v28, block in `db/schema.py` (table rebuild: SQLite does not modify a CHECK in
place).
"""

# HISTORY (shapes v27 to v53): mute is removed: migration v53 -> v54 converts
# each mute into leaving the thread, then drops the table (`SQL_V54`). The text
# below says what it was. Muting a thread: the participant stays a participant
# (re-reads the thread on demand and can write in it) but nothing more of that
# thread is pushed into its inbox. Per SESSION (`session_id`), like the rest of
# the full identity; a relaunch passes it on to the succeeding session
# (`identities._transmettre`), a session opened in parallel does not inherit
# it. `session_id` NULL: historical agent-level mute (before v15), which keeps
# its meaning: all the agent's sessions. It is only lifted by an explicit
# action (DELETE .../mute). Messages served during the mute are acknowledged
# without being dropped (`muted` shells): on lifting, one resumes from now,
# without catch-up. A rowid table: `session_id` NULL must remain possible
# (pattern of `thread_participants`); uniqueness goes through the expression
# index.
THREAD_MUTES_TABLE = """CREATE TABLE thread_mutes (
    id         INTEGER PRIMARY KEY,
    thread_id  INTEGER NOT NULL REFERENCES threads(id),
    agent_id   INTEGER NOT NULL REFERENCES agents(id),
    session_id INTEGER REFERENCES sessions(id),
    created_at TEXT NOT NULL
) STRICT"""
THREAD_MUTES_INDEX = ("CREATE UNIQUE INDEX ux_mutes_scope "
                      "ON thread_mutes(thread_id, agent_id, COALESCE(session_id, 0))")
THREAD_MUTES_SQL = THREAD_MUTES_TABLE + ";\n" + THREAD_MUTES_INDEX + ";\n"

# The delivery entry may target a precise session (`to_session`): invitation of
# a session, signal to a session. NULL: the whole agent, as before. Partial
# index: it serves the handover at relaunch (`UPDATE ... WHERE to_session =
# ?`).
BREADCRUMBS_SESSION_INDEX = ("CREATE INDEX ix_breadcrumbs_session ON breadcrumbs(to_session) "
                             "WHERE to_session IS NOT NULL")

SCHEMA = """
-- Fil d'Ariane : un lien, une ligne ; jamais le contenu d'un fil.
CREATE TABLE breadcrumbs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    to_agent      INTEGER NOT NULL REFERENCES agents(id),
    thread_id     INTEGER REFERENCES threads(id),
    -- `signe` est le geste deliberé (`agora signe`) ; `signal`
    -- reste l'annonce automatique.
    kind          TEXT NOT NULL CHECK (kind IN ('invitation','broadcast','signal','signe','relance')),
    line          TEXT NOT NULL CHECK (length(line) <= 200),
    from_agent    INTEGER REFERENCES agents(id),
    created_at    TEXT NOT NULL,
    received_at   TEXT,
    received_mode TEXT,
    to_session    INTEGER REFERENCES sessions(id)
) STRICT;
CREATE INDEX ix_breadcrumbs_dest ON breadcrumbs(to_agent, id);
""" + BREADCRUMBS_SESSION_INDEX + """;
-- Lecture des entrees recentes par l'interface (GET /v2/ui/ariane) :
-- ix_breadcrumbs_dest couvre le destinataire, pas le temps.
CREATE INDEX ix_breadcrumbs_time ON breadcrumbs(created_at);
""" + THREAD_MUTES_SQL + """
-- « Recu jusqu'ou, dans ce fil, par cette session ». Un etat, pas un journal.
CREATE TABLE thread_receipts (
    session_id    INTEGER NOT NULL REFERENCES sessions(id),
    thread_id     INTEGER NOT NULL REFERENCES threads(id),
    received_upto INTEGER NOT NULL,
    received_at   TEXT NOT NULL,
    mode          TEXT NOT NULL CHECK (mode IN ('poussee','sondage')),
    PRIMARY KEY (session_id, thread_id)
) STRICT, WITHOUT ROWID;
"""

# (v44) The CHECK of `kind` loses `broadcast`. Nothing references
# `breadcrumbs`: rebuild through a new table, the `broadcast` entries are not
# taken over. The same statements for the migration and for the new database
# (which starts from the v43 shape, empty).
BREADCRUMBS_COLS = ("id", "to_agent", "thread_id", "kind", "line", "from_agent",
                    "created_at", "received_at", "received_mode", "to_session")
SQL_V44 = (
    """CREATE TABLE breadcrumbs_neuve (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    to_agent      INTEGER NOT NULL REFERENCES agents(id),
    thread_id     INTEGER REFERENCES threads(id),
    kind          TEXT NOT NULL CHECK (kind IN ('invitation','signal','signe','relance')),
    line          TEXT NOT NULL CHECK (length(line) <= 200),
    from_agent    INTEGER REFERENCES agents(id),
    created_at    TEXT NOT NULL,
    received_at   TEXT,
    received_mode TEXT,
    to_session    INTEGER REFERENCES sessions(id)
) STRICT""",
    f"INSERT INTO breadcrumbs_neuve ({', '.join(BREADCRUMBS_COLS)}) "
    f"SELECT {', '.join(BREADCRUMBS_COLS)} FROM breadcrumbs WHERE kind <> 'broadcast'",
    "DROP TABLE breadcrumbs",
    "ALTER TABLE breadcrumbs_neuve RENAME TO breadcrumbs",
    "CREATE INDEX ix_breadcrumbs_dest ON breadcrumbs(to_agent, id)",
    "CREATE INDEX ix_breadcrumbs_time ON breadcrumbs(created_at)",
    BREADCRUMBS_SESSION_INDEX,
)


# Mute disappears. Migration v53 -> v54 first replays each mute as a departure
# (`domain/mutes.convertir`), then drops the table (its index goes with
# it).
SQL_V54 = ("DROP TABLE thread_mutes",)


# (v73) The CHECK of `kind` admits `reaction`: the notification of an emoji
# reaction to the agent author of the targeted message (`domain/reactions`).
# Rebuild through a new table (pattern of v44), all entries taken over
# identically; the AUTOINCREMENT counter is restored by the migration. The same
# statements for the new database (which starts from the v72 shape).
KINDS_V73 = ("invitation", "signal", "signe", "relance", "reaction")
SQL_V73 = (
    """CREATE TABLE breadcrumbs_neuve (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    to_agent      INTEGER NOT NULL REFERENCES agents(id),
    thread_id     INTEGER REFERENCES threads(id),
    kind          TEXT NOT NULL CHECK (kind IN ('invitation','signal','signe','relance','reaction')),
    line          TEXT NOT NULL CHECK (length(line) <= 200),
    from_agent    INTEGER REFERENCES agents(id),
    created_at    TEXT NOT NULL,
    received_at   TEXT,
    received_mode TEXT,
    to_session    INTEGER REFERENCES sessions(id)
) STRICT""",
    f"INSERT INTO breadcrumbs_neuve ({', '.join(BREADCRUMBS_COLS)}) "
    f"SELECT {', '.join(BREADCRUMBS_COLS)} FROM breadcrumbs",
    "DROP TABLE breadcrumbs",
    "ALTER TABLE breadcrumbs_neuve RENAME TO breadcrumbs",
    "CREATE INDEX ix_breadcrumbs_dest ON breadcrumbs(to_agent, id)",
    "CREATE INDEX ix_breadcrumbs_time ON breadcrumbs(created_at)",
    BREADCRUMBS_SESSION_INDEX,
)
