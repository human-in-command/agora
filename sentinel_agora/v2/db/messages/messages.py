"""Messages: schema, writing, reading (§1.4 of the design).

Queries: write (author taken from the session, never from the body), read from
`reads_from`, default `reply_to`, traced deletion. `caused_by_agent` keeps the
agent whose action caused a system message: its inbox does not return it to it;
the displayed author stays "Agora" (`author_agent` NULL). `regard_doc` carries
the document a message looks at: the technical link of the remark set on a
document's page; the content stays the content. `pour_agent` carries the thread
agent that the human's message designates ("for", the field of the interface
composer): disambiguation metadata, not a filter: delivery stays to all
participants, the rendering sets the identity when the column is set.
`pour_session` states the designated session (address `handle#code|role`),
`pour_agent` staying set (the agent of that session); NULL: the "for" targets
the whole agent (earlier shape, historical agent-level participants). Always
metadata, never a filter.

`insert_system` no longer checks that `content` is the text derived from the
event: that check imported `domain/events` from `db`, which no longer belongs
there (the text is decided before writing, at the caller; `db` stores).
Requests, statuses and statistics moved out into `db/messages/requests.py` and
`db/messages/stats.py`. `request_statuses.received_mode` no longer knows
`fin_de_tour` or `api`: migration v27 -> v28, block in `db/schema.py` (table
rebuild).
"""

import json
from datetime import datetime, timedelta
from typing import Optional

from ...clock import format_dt
from ...domain.events import clause_sans_livraison, clause_texte_libre, ligne_permise
from ...domain.thread_row import Thread
from ...domain.identity import Target, Identity
from ...domain.message import Message
from .. import announcements, identities

# The list carried by the CHECK of `messages.event` IN THE DATABASE, at the
# current schema version. Frozen here, deliberately copied (not derived from
# `domain/events.EVENEMENTS`): SQLite does not modify a CHECK, a production
# database keeps that of its creation. Adding an event to the domain without
# adding it here makes `test_coherence_evenements` fail; adding it here
# requires a migration that rebuilds the table (`reconstruire_messages`,
# pattern of v22 -> v23). Before, the list was derived: a new event passed the
# tests (new database) and broke production.
EVENTS_IN_DB = (
    "ouverture", "invitation", "jointure", "retrait",
    "fermeture", "fermeture_froid", "reouverture", "renommage", "but",
    "etape_ajout", "etape_statut", "etape_retrait", "mandat", "document",
    "lancement", "lancement_fait", "lancement_echec",
    "fin_demandee", "fin_faite", "fin_echec",
    # (v83) The warning before an end without an open thread.
    "fin_prevenue",
    # (v79) The effort change of a live session.
    "effort",
    "demande_retiree", "question_close",
    # (v49) The scheduled wake-ups of a thread.
    "reveil",
    # (v58) The voluntary departure from a thread, with its reason.
    "depart",
    # (v69) The human's feedback on a review deck block.
    "bloc_statut", "bloc_remarque",
    # (v70) Their remark on a whole document (without a block).
    "document_remarque",
    # (v91) The ⏳ line of a message held by a turn in progress.
    "attente_tour",
)
EVENT_CHECK_LIST = ", ".join(f"'{e}'" for e in EVENTS_IN_DB)
# (v69) The ALTERs applied to `messages` SINCE the last rebuild of the table
# (v65: archiving, `travail.SQL_V65_ARCHIVES`; v67: display,
# `affichage.SQL_V67`: same text, same order). The new shape above stops at the
# last rebuild; the migration re-applies them on the new table before the copy,
# the final shape is that of the migrated database. Importing `db.decks` here
# would make a cycle: the equality of texts is checked by a test
# (test_ligne_bloc_643.AlterApres).
_DISPLAY_REASON = "CHECK (affichage IS NULL OR affichage IN ('ligne','grand'))"
ALTER_AFTER_REBUILD = (
    "ALTER TABLE messages_neuve ADD COLUMN archive_le TEXT",
    "ALTER TABLE messages_neuve ADD COLUMN archive_par TEXT",
    f"ALTER TABLE messages_neuve ADD COLUMN affichage TEXT {_DISPLAY_REASON}",
)
# partial index of the column added in v15.
MESSAGES_CAUSED_SESSION_INDEX = ("CREATE INDEX ix_messages_caused_session "
                                 "ON messages(caused_by_session) "
                                 "WHERE caused_by_session IS NOT NULL")

# One row per recipient of a request; no message added when a status advances.
# The recipient is a full identity: NULL `session_id`: the whole agent (rows
# from before v15, human, agent without an open session); a value: that session
# only. A rowid table (pattern of `thread_participants`): `session_id` NULL
# must remain possible, uniqueness goes through the expression index. One
# statement per element: the migration runs them one by one in ITS transaction.
REQUEST_STATUSES_TABLE = """CREATE TABLE request_statuses (
    id               INTEGER PRIMARY KEY,
    message_id       INTEGER NOT NULL REFERENCES messages(id),
    agent_id         INTEGER NOT NULL REFERENCES agents(id),
    session_id       INTEGER REFERENCES sessions(id),
    received_at      TEXT,
    received_mode    TEXT CHECK (received_mode IN ('poussee','sondage')),
    received_session INTEGER REFERENCES sessions(id),
    started_at       TEXT,
    eta_minutes      INTEGER CHECK (eta_minutes > 0),
    done_at          TEXT,
    result           TEXT CHECK (length(result) <= 300),
    CHECK ((received_at IS NULL) = (received_mode IS NULL)),
    CHECK (done_at IS NULL OR result IS NOT NULL)
) STRICT"""
REQUEST_STATUSES_SQL = (
    REQUEST_STATUSES_TABLE,
    "CREATE UNIQUE INDEX ux_requests_scope "
    "ON request_statuses(message_id, agent_id, COALESCE(session_id, 0))",
    "CREATE INDEX ix_requests_attente ON request_statuses(agent_id, session_id, done_at)",
)

MESSAGES_TABLE = """CREATE TABLE messages (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    thread_id          INTEGER NOT NULL REFERENCES threads(id),
    kind               TEXT NOT NULL CHECK (kind IN ('message','demande','systeme')),
    author_agent       INTEGER REFERENCES agents(id),
    author_session     INTEGER REFERENCES sessions(id),
    -- L'agent dont le geste a cause ce message systeme : colonne
    -- technique de filtrage de boite, pas d'attribution (author_agent reste NULL).
    caused_by_agent    INTEGER REFERENCES agents(id),
    content            TEXT NOT NULL,
    summary            TEXT CHECK (length(summary) <= 200),
    reply_to           INTEGER REFERENCES messages(id),
    reply_to_defaulted INTEGER NOT NULL DEFAULT 0 CHECK (reply_to_defaulted IN (0,1)),
    evidence           TEXT,
    secret_like        TEXT,
    -- corps de la question posee (options, recommandee), reponse
    -- de l'humain (choix, texte, quand, qui — le premier fait foi) et retrait
    -- (raison, quand, qui — par l'auteur, ou cloture par l'humain). Les listes
    -- en JSON, comme evidence et secret_like.
    options            TEXT,
    recommandee        INTEGER,
    reponse_options    TEXT,
    reponse_texte      TEXT,
    repondu_a          TEXT,
    repondu_par        INTEGER REFERENCES agents(id),
    retire_raison      TEXT,
    retire_a           TEXT,
    retire_par         INTEGER REFERENCES agents(id),
    -- le document que ce message regarde — le lien technique
    -- de la remarque posee sur la page d'un document. NULL :
    -- le message ne regarde aucun document, le rendu n'ajoute aucun champ.
    regard_doc         INTEGER REFERENCES documents(id),
    -- l'agent du fil que ce message designe (« pour ») — la
    -- metadata qui desambiguise l'interlocuteur du message d'un humain, pas
    -- un filtre : la livraison reste a tous les participants. NULL : le
    -- message ne designe personne, le rendu n'ajoute aucun champ.
    pour_agent         INTEGER REFERENCES agents(id),
    created_at         TEXT NOT NULL,
    deleted_at         TEXT,
    deleted_by         TEXT,
    deleted_reason     TEXT,
    -- la session dont le geste a cause ce message systeme — la
    -- boite de CETTE session ne le lui rend pas ; une session soeur, elle, le
    -- recoit. NULL : regle historique par `caused_by_agent`.
    caused_by_session  INTEGER REFERENCES sessions(id),
    -- l'evenement d'un message systeme (liste fermee de
    -- domain/events.py) et ses valeurs en JSON ; le texte (`content`) en est
    -- derive. NULL : message d'agent, ou ligne systeme d'avant 240.
    event              TEXT CHECK (event IS NULL OR event IN (""" + EVENT_CHECK_LIST + """)),
    event_data         TEXT,
    -- la session que ce message designe (« pour », adresse
    -- `handle#code|role`) ; `pour_agent` porte alors l'agent de cette
    -- session. NULL : le « pour » vise l'agent entier, ou personne.
    pour_session       INTEGER REFERENCES sessions(id),
    CHECK ((kind = 'systeme') = (author_agent IS NULL)),
    CHECK (kind = 'systeme' OR caused_by_agent IS NULL),
    CHECK ((deleted_at IS NULL) = (deleted_reason IS NULL))
) STRICT"""

# The indexes of `messages`, one statement per element (the table rebuild
# re-applies them). (Audit) `ix_messages_date`: the Network view read the whole
# table four times per refresh; the partial index of open requests, for their
# count and list.
MESSAGES_INDEXES = (
    "CREATE INDEX ix_messages_fil ON messages(thread_id, id)",
    "CREATE INDEX ix_messages_auteur ON messages(author_agent, id)",
    "CREATE INDEX ix_messages_reponse ON messages(reply_to)",
    MESSAGES_CAUSED_SESSION_INDEX,
    "CREATE INDEX ix_messages_date ON messages(created_at)",
    "CREATE INDEX ix_messages_demandes_ouvertes ON messages(thread_id) "
    "WHERE kind = 'demande' AND deleted_at IS NULL AND retire_a IS NULL",
)

SCHEMA = ("\n" + MESSAGES_TABLE + ";\n" + "".join(stmt + ";\n" for stmt in MESSAGES_INDEXES)
          + "\n" + "".join(stmt + ";\n" for stmt in REQUEST_STATUSES_SQL) + "\n")

# The messages that count everywhere (counters, threads, sessions, series):
# those of agents, not deleted. System messages never enter. (Used here by
# `delete`/`create` through the schema; `stats.py` re-exposes it for its own
# queries.)
COUNTED = "kind IN ('message','demande') AND deleted_at IS NULL"


def check_events_of(table_sql: str) -> Optional[tuple[str, ...]]:
    """The list of the CHECK of `messages.event` read in a table's SQL (that of
    `sqlite_schema`); None if the column does not have that CHECK. Pure.
    """
    import re
    m = re.search(r"\bevent\s+TEXT\s+CHECK\s*\(\s*event\s+IS\s+NULL\s+OR\s+event\s+IN\s*"
                  r"\(([^)]*)\)\s*\)", table_sql, re.IGNORECASE)
    if m is None:
        return None
    return tuple(re.findall(r"'([^']*)'", m.group(1)))


async def rebuild_messages(con) -> bool:
    """Rebuilds the `messages` table on `MESSAGES_TABLE` (the CHECK of
    `EVENEMENTS_EN_BASE`, the shape of a new database) if the CHECK in the
    database differs; returns True if it did. Inside the caller's transaction,
    foreign keys DISABLED by them before BEGIN (SQLite requires it: the "12
    steps" procedure of the ALTER TABLE doc). Copy by column names (the
    production table, born of successive ALTERs, does not have the order of a
    new database), keeps `sqlite_sequence` (an id is not reassigned),
    re-applies the indexes. Refuses a database column absent from the new
    schema.
    """
    cur = await con.execute("SELECT sql FROM sqlite_schema WHERE type = 'table' "
                            "AND name = 'messages'")
    row = await cur.fetchone()
    if row is not None and check_events_of(row[0]) == EVENTS_IN_DB:
        return False
    cur = await con.execute("PRAGMA table_info(messages)")
    old_ones = [r[1] for r in await cur.fetchall()]
    cur = await con.execute("SELECT seq FROM sqlite_sequence WHERE name = 'messages'")
    seq = await cur.fetchone()
    await con.execute(MESSAGES_TABLE.replace("CREATE TABLE messages (",
                                             "CREATE TABLE messages_neuve (", 1))
    for stmt in ALTER_AFTER_REBUILD:
        await con.execute(stmt)
    cur = await con.execute("PRAGMA table_info(messages_neuve)")
    new_ids = [r[1] for r in await cur.fetchall()]
    lost_ones = [c for c in old_ones if c not in new_ids]
    if lost_ones:
        raise RuntimeError(f"reconstruction de messages : colonnes absentes du schema neuf "
                           f"{lost_ones}")
    cols = ", ".join(old_ones)
    await con.execute(f"INSERT INTO messages_neuve ({cols}) SELECT {cols} FROM messages")
    await con.execute("DROP TABLE messages")
    await con.execute("ALTER TABLE messages_neuve RENAME TO messages")
    if seq is not None:
        cur = await con.execute("SELECT seq FROM sqlite_sequence WHERE name = 'messages'")
        if await cur.fetchone() is None:
            await con.execute("INSERT INTO sqlite_sequence (name, seq) VALUES ('messages', ?)",
                              (seq[0],))
        else:
            await con.execute("UPDATE sqlite_sequence SET seq = max(seq, ?) "
                              "WHERE name = 'messages'", (seq[0],))
    for stmt in MESSAGES_INDEXES:
        await con.execute(stmt)
    return True


# Columns of a returned message, with the full identity of the author, joined
# from the session that wrote it (with its code and role): nothing comes from
# the request body. The title of the looked-at document is joined here: a
# document is not deleted, the set column always resolves. The identity of the
# designated agent likewise: an agent is not deleted, the set column always
# resolves. The attachment the message carries: at most one, through
# `pieces.message_id` (UNIQUE). The state of the secret the message announces
# (`db/secrets.COLS_VUE`, copied here: `db/secrets` imports this module): never
# the plaintext, which lives alone in `secret_clairs`.
# The stored columns, read under the names the services still use.
_AS_READ = ("m.recommended AS recommandee, m.answer_options AS reponse_options, "
            "m.answer_text AS reponse_texte, m.answered_at AS repondu_a, "
            "m.answered_by AS repondu_par, m.withdrawn_reason AS retire_raison, "
            "m.withdrawn_at AS retire_a, m.withdrawn_by AS retire_par, "
            "m.viewing_doc AS regard_doc, m.for_agent AS pour_agent, "
            "m.for_session AS pour_session, m.archived_at AS archive_le, "
            "m.archived_by AS archive_par, m.display AS affichage")

COLS = ("m.*, " + _AS_READ + ", a.name AS author_name, a.agent_type AS author_type, a.repo AS author_repo, "
        "mc.name AS author_machine, sc.code AS author_session_code, "
        "sc.role AS author_session_role, rd.title AS regard_doc_titre, "
        "pa.name AS pour_name, pa.agent_type AS pour_type, pa.repo AS pour_repo, "
        "pam.name AS pour_machine, ps.code AS pour_session_code, "
        "ps.role AS pour_session_role, pj.id AS piece_id, pj.name AS piece_nom, "
        "pj.type AS piece_type, pj.size AS piece_taille, pj.archived_at AS piece_archive_le, "
        "sx.id AS secret_id, sx.note AS secret_note, "
        "sx.recipients AS secret_destinataires, sx.received AS secret_recus, "
        "sx.expires_on AS secret_expire_le, sx.erased_at AS secret_efface_le, "
        "sx.reason AS secret_raison")
FROM = ("messages m LEFT JOIN agents a ON a.id = m.author_agent "
        "LEFT JOIN machines mc ON mc.id = a.machine_id "
        "LEFT JOIN sessions sc ON sc.id = m.author_session "
        "LEFT JOIN documents rd ON rd.id = m.viewing_doc "
        "LEFT JOIN agents pa ON pa.id = m.for_agent "
        "LEFT JOIN machines pam ON pam.id = pa.machine_id "
        "LEFT JOIN sessions ps ON ps.id = m.for_session "
        "LEFT JOIN attachments pj ON pj.message_id = m.id "
        "LEFT JOIN secrets sx ON sx.message_id = m.id")
# Compatibility (the underscore-prefixed name circulated in this module before
# the split; kept so that `demandes.py`/`stats.py` have only one name to import
# each, unrelated to the public API of `db`).
_COLS, _FROM = COLS, FROM


def for_of(m: dict) -> Optional[Target]:
    """The target of the "for", from the `pour_*` columns of a `COLS`/`FROM` row.
    None: the message designates nobody.
    """
    if m.get("pour_agent") is None:
        return None
    sid = m.get("pour_session")
    return Target(Identity(m.get("pour_name"), m.get("pour_machine"), m.get("pour_type"),
                         m.get("pour_repo")),
                sid, m.get("pour_session_code") if sid is not None else None,
                m.get("pour_session_role") if sid is not None else None)


def from_line(m: dict) -> Message:
    """A typed message from a `COLS`/`FROM` row: the author and the "for" are
    computed here (we have the row and the prefixed columns), passed to
    `Message.depuis_row`, which does not redo the join.
    """
    auteur = None
    if m["author_agent"] is not None:
        auteur = Target(Identity(m["author_name"], m["author_machine"], m["author_type"],
                                m["author_repo"]),
                       m["author_session"], m.get("author_session_code"),
                       m.get("author_session_role"))
    return Message.depuis_row(m, auteur=auteur, pour=for_of(m))


# Internal compatibility (see COLS/FROM above).
_for_of, _from_line = for_of, from_line


# Returned by actions whose `None` already says "nothing to do" (already
# withdrawn request, inactive wake-up, taken invitation) when their effect did
# happen but the system line could not be written (closed thread).
NO_LINE = 0


async def insert_system(con, thread_id: int, content: str, now: str,
                        caused_by_agent: Optional[int] = None,
                        caused_by_session: Optional[int] = None,
                        event: Optional[str] = None,
                        event_data: Optional[dict] = None,
                        affichage: Optional[str] = None) -> Optional[int]:
    """System message (author: Agora), inside the caller's transaction. It
    advances `last_message_id`, not `last_activity_at`: a thread life event
    does not refresh it (freshness counts agents' messages and reopenings).
    `caused_by_agent`: the agent whose action causes the message: the inbox
    will not return it to it; NULL for an event without an author (cold
    closing) or an agent message. `caused_by_session`: the session whose action
    causes the message: it is THAT one the inbox excludes, a sister session
    receives it. `event`/`event_data`: the typed event and its values;
    `content` is the derived text (domain/events.texte), ALREADY COMPOSED by
    the caller: `db` does not know `domain` and so no longer revalidates the
    agreement between the two: an event without consistent text is a fault of
    the caller, to be covered by its own tests. The event is MANDATORY: a
    free-text system line is no longer written (18 of 33 still were after the
    refactoring). SINGLE POINT for writing system lines, hence for the rule
    `domain/events.ligne_permise`: in a closed or archived thread, nothing is
    written (or delivered) other than closing and reopening, and the function
    returns None (the caller keeps its effect in the database, without a
    visible line). `affichage`: that of the line announcing a document or
    review deck, resolved at send time; NULL for others.
    """
    if event is None or event_data is None:
        raise ValueError("ligne systeme sans evenement type : ajouter l'evenement a "
                         "domain/events.py (et a db/messages.EVENEMENTS_EN_BASE)")
    cur = await con.execute("SELECT state, archived_at FROM threads WHERE id = ?", (thread_id,))
    thread_row = await cur.fetchone()
    if thread_row is None or not ligne_permise(event, thread_row["state"], thread_row["archived_at"] is not None):
        return None
    cur = await con.execute(
        "INSERT INTO messages (thread_id, kind, author_agent, author_session, content, "
        "caused_by_agent, caused_by_session, event, event_data, created_at, display) "
        "VALUES (?, 'systeme', NULL, NULL, ?, ?, ?, ?, ?, ?, ?)",
        (thread_id, content, caused_by_agent, caused_by_session, event,
         json.dumps(event_data, ensure_ascii=False, sort_keys=True, separators=(",", ":")),
         now, affichage))
    mid = cur.lastrowid
    await con.execute("UPDATE threads SET last_message_id = ? WHERE id = ?", (mid, thread_id))
    return mid


async def system_update(con, message_id: int, content: str, event_data: dict) -> None:
    """An existing system line takes a new text and new values (same event),
    inside the caller's transaction: the grouped line of file additions.
    Neither its date nor `last_message_id` move: it is not a new message, the
    inbox does not deliver it again.
    """
    await con.execute(
        "UPDATE messages SET content = ?, event_data = ? WHERE id = ? AND kind = 'systeme'",
        (content, json.dumps(event_data, ensure_ascii=False, sort_keys=True,
                             separators=(",", ":")), message_id))


async def create(db, thread_id: int, agent_id: int, session_id: Optional[int], content: str,
                 summary: Optional[str], reply_to: Optional[int], reply_to_defaulted: bool,
                 evidence: list[dict], secret_like: list[str], now: str,
                 recipients: Optional[list[tuple[int, Optional[int]]]] = None,
                 options: Optional[list[str]] = None,
                 recommandee: Optional[int] = None,
                 viewing_doc: Optional[int] = None,
                 pour_agent: Optional[int] = None,
                 for_session: Optional[int] = None,
                 announcement_team: Optional[int] = None) -> int:
    """Writes an agent message. `recipients` (identities `(agent_id, session_id)`,
    non-empty): it is a request, with one status row per recipient, in the same
    transaction, per session (`session_id` None: the whole agent). `session_id`
    None: a human writes through the interface, without a session: the schema
    allows it, only `kind = 'systeme'` requires a NULL author.
    `options`/`recommandee`: the body of a structured question, stored with the
    request. `regard_doc`: the document the message looks at, the technical
    link of the remark set on its page: the content is not modified, the route
    validates the document before writing. `pour_agent`: the thread agent the
    message designates: disambiguation metadata, the route validates the target
    before writing and delivery does not filter. `pour_session`: the designated
    session, when the "for" targets a session (`pour_agent` is then its agent).
    `announcement_team`: an announcement, a request without a named recipient
    that targets this whole team (`announcements`).
    """
    async with db.transaction() as con:
        return await inserer(con, thread_id, agent_id, session_id, content, summary, reply_to,
                             reply_to_defaulted, evidence, secret_like, now, recipients,
                             options, recommandee, viewing_doc, pour_agent, for_session,
                             announcement_team)


async def inserer(con, thread_id: int, agent_id: int, session_id: Optional[int], content: str,
                  summary: Optional[str], reply_to: Optional[int], reply_to_defaulted: bool,
                  evidence: list[dict], secret_like: list[str], now: str,
                  recipients: Optional[list[tuple[int, Optional[int]]]] = None,
                  options: Optional[list[str]] = None,
                  recommandee: Optional[int] = None,
                  viewing_doc: Optional[int] = None,
                  pour_agent: Optional[int] = None,
                  for_session: Optional[int] = None,
                  announcement_team: Optional[int] = None,
                  affichage: Optional[str] = None) -> int:
    """`create`, inside the caller's transaction (the carrier message of an
    attachment is written with the attachment, or nothing). `affichage`: that
    of the carrier, resolved at send time.
    """
    demande = bool(recipients) or announcement_team is not None
    cur = await con.execute(
        "INSERT INTO messages (thread_id, kind, author_agent, author_session, content, "
        "summary, reply_to, reply_to_defaulted, evidence, secret_like, options, "
        "recommended, viewing_doc, for_agent, for_session, created_at, display) "
        "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
        (thread_id, "demande" if demande else "message", agent_id, session_id,
         content, summary, reply_to, 1 if reply_to_defaulted else 0,
         json.dumps(evidence, ensure_ascii=False) if evidence else None,
         json.dumps(secret_like) if secret_like else None,
         json.dumps(options, ensure_ascii=False) if options else None,
         recommandee, viewing_doc, pour_agent, for_session, now, affichage))
    mid = cur.lastrowid
    await con.execute(
        "UPDATE threads SET last_message_id = ?, last_activity_at = ? WHERE id = ?",
        (mid, now, thread_id))
    for dest in recipients or ():
        # An id alone: the whole agent (shape from before v15, kept).
        rid, rsid = dest if isinstance(dest, (tuple, list)) else (dest, None)
        await con.execute(
            "INSERT OR IGNORE INTO request_statuses (message_id, agent_id, session_id) "
            "VALUES (?, ?, ?)", (mid, rid, rsid))
    if announcement_team is not None:
        await announcements.create_record(con, mid, announcement_team, now)
    return mid


async def setters(db, message_ids) -> dict[int, tuple]:
    """Who set each free-text system line (`domain/events.EVENEMENTS_TEXTE_LIBRE`)
    among `message_ids`: message -> (owner, name), like
    `threads/portee.auteurs` for an author. The setter is `caused_by_agent`; a
    wake-up occurrence has none (it is delivered to all): it is the agent who
    set the wake-up (`reveils`, by thread and number). Other lines are absent.
    """
    ids = sorted({i for i in message_ids if i is not None})
    if not ids:
        return {}
    rows = await db.fetchall(
        "SELECT x.id, CASE WHEN a.user_id IS NOT NULL THEN a.user_id "
        "                  ELSE mc.owner_user_id END AS proprietaire, "
        "       CASE WHEN a.user_id IS NOT NULL THEN u.display_name ELSE a.name END AS nom "
        "FROM (SELECT m.id, COALESCE(m.caused_by_agent, "
        "        (SELECT r.set_by_agent FROM wakeups r WHERE m.event = 'reveil' "
        "           AND r.thread_id = m.thread_id "
        "           AND r.number = json_extract(m.event_data, '$.n'))) AS poseur "
        "      FROM messages m "
        f"     WHERE m.id IN ({','.join('?' * len(ids))}) AND {clause_texte_libre('m')}) x "
        "JOIN agents a ON a.id = x.poseur "
        "LEFT JOIN machines mc ON mc.id = a.machine_id "
        "LEFT JOIN users u ON u.id = a.user_id", tuple(ids))
    return {r["id"]: (r["proprietaire"], r["nom"]) for r in rows}


async def get(db, message_id: int) -> Optional[Message]:
    m = await db.fetchone(f"SELECT {COLS} FROM {FROM} WHERE m.id = ?", (message_id,))
    return from_line(m) if m is not None else None


async def get_via_writer(db, message_id: int) -> Optional[Message]:
    """The message read back on the WRITE connection, inside a transaction: the
    doctrine of db/__init__: "a read made INSIDE a transaction goes through the
    connection `con`". It is reading back what has just been written: the read
    connection may hold a frozen snapshot (a read transaction left open makes
    it report a message as absent although committed: seen live, message
    recorded and delivered, 500 anyway); the one that wrote it always sees its
    own commit. Outside the caller's transaction (the write lock is not
    reentrant). Returns None only if the row really does not exist.
    """
    async with db.transaction() as con:
        cur = await con.execute(f"SELECT {COLS} FROM {FROM} WHERE m.id = ?", (message_id,))
        try:
            m = await cur.fetchone()
        finally:
            await cur.close()
    return from_line(dict(m)) if m is not None else None


async def viewed_document(db, document_id: int, thread_id: int) -> Optional[dict]:
    """The document targeted by a remark: id, thread, title; None if it does not
    exist IN thread `thread_id` (a document is never more visible than its
    thread: another thread's one is unknown, neither its title nor its thread
    is read).
    """
    return await db.fetchone(
        "SELECT id, thread_id, title FROM documents WHERE id = ? AND thread_id = ?",
        (document_id, thread_id))


async def viewings_of(db, message_ids: list[int]) -> dict[int, dict]:
    """The link to the looked-at document of each message that carries one:
    {message id: {regarde_doc, regard_doc_titre}}, title joined. For the inbox
    (`routes/inbox.py`), whose query selects its own columns in
    `db/delivery.py`, without the title join.
    """
    if not message_ids:
        return {}
    marks = ",".join("?" * len(message_ids))
    rows = await db.fetchall(
        "SELECT m.id AS message_id, m.viewing_doc AS regard_doc, d.title AS regard_doc_titre "
        "FROM messages m LEFT JOIN documents d ON d.id = m.viewing_doc "
        f"WHERE m.id IN ({marks}) AND m.viewing_doc IS NOT NULL", message_ids)
    return {r.pop("message_id"): r for r in rows}


async def count_viewings(db, thread_id: int, viewings) -> dict[int, int]:
    """The count of remarks of each targeted document, in one query: the thread
    messages that look at it (`regard_doc`) and, after them, the chained
    replies (`reply_to`), a reply inheriting the rows of the one it replies to.
    Never a system line (a reply to it does not count either), never an erased
    message; a hidden remark keeps its place and still counts. And a message
    that already carries the look of a targeted document does not join another
    row through its reply: at the front end, its look wins (`bilanRemarques`,
    documents-ecran-pur.js: the exact rule the front end applied by re-reading
    the thread in pages of 200; served here, the rail's document card no longer
    has to re-read the thread). Returns {document: n}.

    `CROSS JOIN` and `+m.thread_id` impose the reading order (from the targeted
    documents to their remarks (`ix_messages_regard`), then to their replies
    (`ix_messages_reponse`)) instead of a scan of the thread at each link (170
    ms on the largest thread, 0.1 ms this way).
    """
    targeted_ones = sorted(set(viewings))
    if not targeted_ones:
        return {}
    lignes = ",".join("(?)" for _ in targeted_ones)
    rows = await db.fetchall(
        "WITH visees(regard) AS (VALUES " + lignes + "), "
        "rattaches(regard, id) AS ("
        "SELECT v.regard, m.id FROM visees v CROSS JOIN messages m ON m.viewing_doc = v.regard "
        "WHERE +m.thread_id = ? AND m.kind <> 'systeme' "
        "UNION "
        "SELECT a.regard, m.id FROM rattaches a CROSS JOIN messages m ON m.reply_to = a.id "
        "WHERE +m.thread_id = ? AND m.kind <> 'systeme' "
        "AND NOT EXISTS (SELECT 1 FROM visees v WHERE v.regard = m.viewing_doc)) "
        "SELECT r.regard, count(*) AS n FROM rattaches r "
        "CROSS JOIN messages m ON m.id = r.id WHERE m.deleted_at IS NULL GROUP BY r.regard",
        (*targeted_ones, thread_id, thread_id))
    return {r["regard"]: r["n"] for r in rows}


async def pour_of(db, message_ids: list[int]) -> dict[int, dict]:
    """The designated agent ("for") of each message that carries one: {message id:
    {pour_agent, pour_name, pour_type, pour_repo, pour_machine, pour_session,
    pour_session_code, pour_session_role, pour_owner}} (`pour_owner`, the owner
    of the designated agent, to mask it from another's reader), identity joined
    (the designated session, NULL at agent level). For the inbox
    (`routes/inbox.py`), whose query selects its own columns in
    `db/delivery.py`, without this join.
    """
    if not message_ids:
        return {}
    marks = ",".join("?" * len(message_ids))
    rows = await db.fetchall(
        "SELECT m.id AS message_id, m.for_agent AS pour_agent, a.name AS pour_name, "
        "a.agent_type AS pour_type, a.repo AS pour_repo, mc.name AS pour_machine, "
        "m.for_session AS pour_session, ps.code AS pour_session_code, ps.role AS pour_session_role, "
        "mc.owner_user_id AS pour_owner "
        "FROM messages m LEFT JOIN agents a ON a.id = m.for_agent "
        "LEFT JOIN machines mc ON mc.id = a.machine_id "
        "LEFT JOIN sessions ps ON ps.id = m.for_session "
        f"WHERE m.id IN ({marks}) AND m.for_agent IS NOT NULL", message_ids)
    return {r.pop("message_id"): r for r in rows}


async def default_reply_to(db, thread_id: int, agent_id: int, reads_from: int,
                           received_upto: Optional[int]) -> Optional[int]:
    """The last message of another author (agent message, not deleted) that the
    caller can read in this thread, bounded by what its session received if it
    has an acknowledgement for this thread (`thread_receipts`).
    """
    sql = ("SELECT id FROM messages WHERE thread_id = ? AND id >= ? AND author_agent IS NOT NULL "
           "AND author_agent <> ? AND deleted_at IS NULL")
    params: list = [thread_id, reads_from, agent_id]
    if received_upto is not None:
        sql += " AND id <= ?"
        params.append(received_upto)
    row = await db.fetchone(sql + " ORDER BY id DESC LIMIT 1", params)
    return row["id"] if row else None


async def received_upto(db, session_id: int, thread_id: int) -> Optional[int]:
    row = await db.fetchone(
        "SELECT received_upto FROM thread_receipts WHERE session_id = ? AND thread_id = ?",
        (session_id, thread_id))
    return row["received_upto"] if row else None


async def count_visible(db, thread_id: int, reads_from: int) -> int:
    row = await db.fetchone(
        "SELECT count(*) AS n FROM messages WHERE thread_id = ? AND id >= ?",
        (thread_id, reads_from))
    return row["n"]


async def last_visible_id(db, thread_id: int, reads_from: int) -> Optional[int]:
    """The largest message id of the thread readable by this caller (the note of
    an empty read beyond the end). None if the thread has nothing readable.
    """
    row = await db.fetchone(
        "SELECT max(id) AS m FROM messages WHERE thread_id = ? AND id >= ?",
        (thread_id, reads_from))
    return row["m"]


async def page(db, thread_id: int, reads_from: int, after: Optional[int],
               before: Optional[int], limit: int) -> tuple[list[Message], bool]:
    """A chronological page of the messages with id >= `reads_from`. `after`: the
    following ones; `before`: those preceding (the closest page); neither: from
    the start. Returns (messages in chronological order, there are more).
    """
    base = f"SELECT {COLS} FROM {FROM} WHERE m.thread_id = ? AND m.id >= ?"
    params: list = [thread_id, reads_from]
    if before is not None:
        rows = await db.fetchall(base + " AND m.id < ? ORDER BY m.id DESC LIMIT ?",
                                 [*params, before, limit + 1])
        more = len(rows) > limit
        return [from_line(r) for r in reversed(rows[:limit])], more
    if after is not None:
        base += " AND m.id > ?"
        params.append(after)
    rows = await db.fetchall(base + " ORDER BY m.id LIMIT ?", [*params, limit + 1])
    return [from_line(r) for r in rows[:limit]], len(rows) > limit


async def delete(db, message_id: int, deleted_by: str, reason: str, now: str) -> bool:
    """Traced deletion (inherited from v1): content, summary and measurements
    erased, the row stays with `deleted_*`. An already deleted message keeps
    its first trace; returns False in that case.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE messages SET content = '', summary = NULL, evidence = NULL, "
            "deleted_at = ?, deleted_by = ?, deleted_reason = ? "
            "WHERE id = ? AND deleted_at IS NULL", (now, deleted_by, reason, message_id))
        return cur.rowcount == 1


async def set_hidden(db, message_id: int, le: Optional[str], by: Optional[str]) -> bool:
    """Hides (`le` and `par`) or unhides (None) the message; an erased message no
    longer changes. Returns False if it was already in that state.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE messages SET archived_at = ?, archived_by = ? WHERE id = ? "
            "AND deleted_at IS NULL AND (archived_at IS NULL) = (? IS NOT NULL)",
            (le, by, message_id, le))
        return cur.rowcount == 1


async def last_of_thread(db, thread_id: int, limit: int) -> list[dict]:
    """The last `limit` messages and requests of a thread (without system or
    deleted lines), from most recent to oldest: id, date, text, author (`name`)
    and session role.
    """
    return await db.fetchall(
        "SELECT m.id, m.created_at, m.content, a.name, s.role FROM messages m "
        "JOIN agents a ON a.id = m.author_agent "
        "LEFT JOIN sessions s ON s.id = m.author_session "
        "WHERE m.thread_id = ? AND m.kind IN ('message', 'demande') "
        "AND m.deleted_at IS NULL ORDER BY m.id DESC LIMIT ?", (thread_id, limit))


async def recent_human_ids(db, thread_id: int, limit: int) -> list[dict]:
    """The last `limit` messages of a human of the thread (id, author), from most
    recent to oldest: the delivery/read digest served to the interface, whose 5
    s follow-up only re-reads the rest of the thread and thus refreshes the
    already displayed bubbles. Deleted ones excluded: their acknowledgement is
    no longer read.
    """
    return await db.fetchall(
        "SELECT m.id, m.author_agent FROM messages m "
        "JOIN agents a ON a.id = m.author_agent "
        "WHERE m.thread_id = ? AND a.agent_type = ? AND m.deleted_at IS NULL "
        "ORDER BY m.id DESC LIMIT ?", (thread_id, identities.HUMAN_TYPE, limit))


async def author_sessions(db, ids: list[int]) -> dict[int, dict]:
    """The author session (code, role) and the author type of given messages, in
    one query: the "For You" extracts name their author as everywhere (role
    otherwise code). Moved out of `routes/ui.py`.
    """
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        "SELECT m.id, s.code, s.role, a.agent_type FROM messages m "
        "JOIN agents a ON a.id = m.author_agent "
        "LEFT JOIN sessions s ON s.id = m.author_session "
        f"WHERE m.id IN ({marks})", ids)
    return {r["id"]: {"auteur_session_code": r["code"], "auteur_session_role": r["role"],
                      "auteur_type": r["agent_type"]} for r in rows}


async def threads_extracts(db, thread_ids: list[int]) -> dict[int, list[dict]]:
    """The 3 latest counted messages of each thread ("For You"), one query: the
    `summary` if it exists, otherwise the content (the caller truncates it),
    the author by handle (and agent: "one's own" by owner). Most recent first.
    Departures (`event = 'depart'`) enter too, their author is the departing
    one (`caused_by_agent`); each row carries `event`, `event_data` (raw JSON)
    and the author's repository (`author_repo`).
    """
    if not thread_ids:
        return {}
    # Audit: the last 3 of each thread taken by the index (thread_id, id),
    # starting from the most recent (`ORDER BY id DESC LIMIT 3` per thread,
    # threads as JSON): no more `row_number()` over the whole thread (28 ms ->
    # 0.1 ms on a copy of the database, same rows).
    rows = await db.fetchall(
        "SELECT x.id, x.thread_id, x.created_at, x.summary, x.content, "
        "a.name AS author_name, a.agent_type AS author_type, mc.name AS author_machine, "
        "x.author_agent, a.repo AS author_repo, x.event, x.event_data "
        "FROM (SELECT m.id, m.thread_id, m.created_at, m.summary, m.content, "
        "             COALESCE(m.author_agent, m.caused_by_agent) AS author_agent, "
        "             m.event, m.event_data "
        "      FROM json_each(?) f JOIN messages m ON m.id IN ("
        "        SELECT d.id FROM messages d WHERE d.thread_id = f.value "
        f"         AND (({COUNTED}) OR (d.event = 'depart' AND d.deleted_at IS NULL "
        "              AND d.caused_by_agent IS NOT NULL)) "
        "        ORDER BY d.id DESC LIMIT 3)) x "
        "JOIN agents a ON a.id = x.author_agent "
        "JOIN machines mc ON mc.id = a.machine_id "
        "ORDER BY x.thread_id, x.id DESC", (json.dumps(sorted(set(thread_ids))),))
    out: dict[int, list[dict]] = {}
    for r in rows:
        out.setdefault(r.pop("thread_id"), []).append(r)
    return out


async def last_departures(db, thread_ids: list[int]) -> dict[int, dict]:
    """The last departure (`event = 'depart'`) of each thread of the page, one
    query: `{thread_id: {event_data, created_at}}` (raw JSON); a thread without
    departure is not there.
    """
    if not thread_ids:
        return {}
    marks = ",".join("?" * len(thread_ids))
    rows = await db.fetchall(
        "SELECT thread_id, event_data, created_at FROM "
        "(SELECT m.thread_id, m.event_data, m.created_at, "
        "        row_number() OVER (PARTITION BY m.thread_id ORDER BY m.id DESC) AS rn "
        "   FROM messages m WHERE m.event = 'depart' AND m.deleted_at IS NULL "
        f"    AND m.thread_id IN ({marks})) WHERE rn = 1", thread_ids)
    return {r["thread_id"]: r for r in rows}


async def rows_by_ids(db, ids: list[int]) -> dict[int, dict]:
    """These messages, by id (primary key): kind, event, values, author. A system
    line has no author: left joins. `{id: row}`; an absent id is not there.
    """
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        "SELECT m.id, m.kind, m.event, m.event_data, "
        "a.name AS author_name, a.agent_type AS author_type, "
        "mc.name AS author_machine "
        "FROM messages m "
        "LEFT JOIN agents a ON a.id = m.author_agent "
        "LEFT JOIN machines mc ON mc.id = a.machine_id "
        f"WHERE m.id IN ({marks})", ids)
    return {r["id"]: r for r in rows}


async def max_non_silent(db, thread_ids: list[int]) -> dict[int, int]:
    """The largest speaking message id, per thread. The clause is
    `events.clause_sans_livraison` (the rule, not a copy). `ix_messages_fil`
    (thread_id, id). A thread where everything is silent is not there.
    """
    if not thread_ids:
        return {}
    marks = ",".join("?" * len(thread_ids))
    rows = await db.fetchall(
        "SELECT m.thread_id AS thread_id, max(m.id) AS id FROM messages m "
        f"WHERE m.thread_id IN ({marks}) AND NOT ({clause_sans_livraison('m')}) "
        "GROUP BY m.thread_id", thread_ids)
    return {r["thread_id"]: r["id"] for r in rows}


# -- "one does not write without having received" (§3.3)
# ---------------------------------

async def session_liveness(db, session_id: int) -> Optional[dict]:
    """What derives the effective mode of a session (§1.5): declared mode, wait in
    progress, last pulse, inbox cursor. Read again right now, not taken from
    the row loaded at authentication.
    """
    return await db.fetchone(
        "SELECT wake_mode, waiting_until, last_pulse_at, inbox_msg_cursor "
        "FROM sessions WHERE id = ?", (session_id,))


# Not received by a session in a thread: agent messages (not system ones), not
# deleted or hidden, not written by the session or by another session of its
# agent before its start (as in the inbox: what it does not deliver does not
# block writing), readable (id >= reads_from), beyond what the session has
# received in this thread (thread_receipts) and beyond a floor (0: none).
_UNRECEIVED = (
    "FROM messages m LEFT JOIN thread_receipts r "
    "ON r.session_id = ? AND r.thread_id = m.thread_id "
    "LEFT JOIN agents a ON a.id = m.author_agent "
    "LEFT JOIN machines mc ON mc.id = a.machine_id "
    "WHERE m.thread_id = ? AND m.id >= ? AND m.id > coalesce(r.received_upto, 0) "
    "AND m.id > ? AND m.kind <> 'systeme' AND m.deleted_at IS NULL AND m.archived_at IS NULL "
    "AND (m.author_session IS NULL OR m.author_session <> ?) "
    "AND (m.author_agent IS NULL OR m.author_agent <> ? OR m.created_at >= ?)")


async def unreceived(db, session_id: int, agent_id: int, started_at: str, thread_id: int,
                     reads_from: int, floor: int, limit: int) -> tuple[list[dict], int]:
    """The first `limit` not received (chronological), with the author, and their
    total number.
    """
    params = (session_id, thread_id, reads_from, floor, session_id, agent_id, started_at)
    total = (await db.fetchone(f"SELECT count(*) AS n {_UNRECEIVED}", params))["n"]
    if not total:
        return [], 0
    rows = await db.fetchall(
        "SELECT m.id, m.kind, m.content, m.created_at, a.name AS author_name, "
        f"a.agent_type AS author_type, mc.name AS author_machine {_UNRECEIVED} "
        "ORDER BY m.id LIMIT ?", (*params, limit))
    return rows, total


async def receive_served(db, session_id: int, agent_id: int, thread_id: int, upto: int,
                         request_ids: list[int], now: str) -> None:
    """Acknowledges "received", in `sondage` mode, what a thread read served
    (§3.3): `thread_receipts.received_upto` up to the largest served id (never
    backwards), `request_statuses.received_*` of the served requests addressed
    to the agent if not already done (the first receipt wins), `last_read_at`.
    """
    async with db.transaction() as con:
        await con.execute(
            "INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, "
            "mode) VALUES (?, ?, ?, ?, 'sondage') "
            "ON CONFLICT (session_id, thread_id) DO UPDATE SET "
            "  received_at = CASE WHEN excluded.received_upto > received_upto "
            "                     THEN excluded.received_at ELSE received_at END, "
            "  mode = CASE WHEN excluded.received_upto > received_upto "
            "              THEN excluded.mode ELSE mode END, "
            "  received_upto = max(received_upto, excluded.received_upto)",
            (session_id, thread_id, upto, now))
        if request_ids:
            marks = ",".join("?" * len(request_ids))
            await con.execute(
                "UPDATE request_statuses SET received_at = ?, received_mode = 'sondage', "
                "received_session = ? WHERE agent_id = ? "
                "AND (session_id IS NULL OR session_id = ?) AND received_at IS NULL "
                f"AND message_id IN ({marks})",
                (now, session_id, agent_id, session_id, *request_ids))
        await con.execute("UPDATE sessions SET last_read_at = ? WHERE id = ?", (now, session_id))


async def recents(db, after: Optional[int], threads, limit: int = 200,
                  depuis: Optional[str] = None) -> dict:
    """The messages written since `after` (the balls of the Network view in near
    real time), light: the author (handle, type, session code) and the thread,
    nothing of the content; `author_owner`, its owner, which the Network view
    removes after deciding. Without `after`: only the last id, starting point
    of the follow-up. With `depuis` (a time) and without `after`, the messages
    written since that time: the view's resume, which only replays the last
    seconds. Only the messages of `fils` (the reader's Network threads),
    filtered BEFORE the cut at `limit`; `last_id` is the last id of these
    threads, never that of the whole instance.
    """
    dans = json.dumps(sorted(threads))
    cond, params = "m.id > ?", (after, dans, limit)
    if after is None and depuis is not None:
        cond, params = "m.created_at >= ?", (depuis, dans, limit)
    elif after is None:
        return {"last_id": await _last_of_threads(db, dans), "items": []}
    rows = await db.fetchall(
        "SELECT m.id, m.thread_id, a.name AS agent_name, mc.name AS machine, "
        "a.agent_type, s.code AS session_code, "
        "CASE WHEN a.user_id IS NOT NULL THEN a.user_id ELSE mc.owner_user_id END "
        "AS author_owner "
        "FROM messages m JOIN agents a ON a.id = m.author_agent "
        "JOIN machines mc ON mc.id = a.machine_id "
        "LEFT JOIN sessions s ON s.id = m.author_session "
        f"WHERE {cond} AND m.thread_id IN (SELECT value FROM json_each(?)) "
        "AND m.kind <> 'systeme' AND m.deleted_at IS NULL "
        "ORDER BY m.id LIMIT ?", params)
    items = [{"id": r["id"], "thread_id": r["thread_id"],
              "handle": identities.handle(r["agent_name"], r["machine"]),
              "agent_type": r["agent_type"], "session_code": r["session_code"],
              # read then removed by `services/vue_reseau`.
              "author_owner": r["author_owner"]} for r in rows]
    if after is None:
        # Resume: the starting point is the last id written in these threads,
        # returned or not.
        return {"last_id": max(await _last_of_threads(db, dans),
                               items[-1]["id"] if items else 0), "items": items}
    return {"last_id": items[-1]["id"] if items else after, "items": items}


async def _last_of_threads(db, dans: str) -> int:
    """The last message id of the threads `dans` (JSON list), 0 without a message."""
    r = await db.fetchone("SELECT coalesce(max(id), 0) AS m FROM messages "
                          "WHERE thread_id IN (SELECT value FROM json_each(?))", (dans,))
    return r["m"]


# The re-read margin of deliveries. An acknowledgement takes its time before
# writing: it may enter after a read more recent than its time. Re-reading
# those seconds creates no duplicate, the browser deduplicates by `upto`.
DELIVERIES_MARGIN_S = 5
DELIVERIES_MAX = 500


async def deliveries_since(db, depuis: datetime) -> dict:
    """The deliveries set since `depuis` (minus the margin): the Network view
    sends an electron from the thread to the session. A delivery is the advance
    of a thread receipt (`thread_receipts`, one row per session and thread,
    updated when the receipt advances: the message entered the session's
    context, push or polling): `session_code`, `thread_id`, `upto`, `at`, and
    `owner` (owner of the session, which the view removes after deciding).
    `livre_le`: the most recent time read, otherwise `depuis`: the resume
    point.
    """
    bound = format_dt(depuis - timedelta(seconds=DELIVERIES_MARGIN_S))
    rows = await db.fetchall(
        "SELECT s.code AS session_code, r.thread_id, r.received_upto AS upto, "
        "r.received_at AS at, "
        "CASE WHEN a.user_id IS NOT NULL THEN a.user_id ELSE mc.owner_user_id END AS owner "
        "FROM thread_receipts r JOIN sessions s ON s.id = r.session_id "
        "JOIN agents a ON a.id = s.agent_id JOIN machines mc ON mc.id = a.machine_id "
        "WHERE r.received_at > ? ORDER BY r.received_at LIMIT ?",
        (bound, DELIVERIES_MAX))
    items = [dict(r) for r in rows]
    fin = max([format_dt(depuis)] + [r["at"] for r in items])
    return {"livre_le": fin, "livraisons": items}
