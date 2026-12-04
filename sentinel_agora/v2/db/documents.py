"""Markdown documents deposited on a thread.

A document carries the long text: the exploration report of a ticket, the study
that does not fit in a message. The thread stays short: the deposit writes a
single system line in it ("Document « <title> » deposé par <author>") and the
content lives in its own page, rendered by the interface's Markdown engine.

Minimal v1: create, list, read. No editing: a correction is a new document (the
thread carries its line, like the rest). Deletion, for good (`supprimer`).

No entry in the decision register: it traces what commits the thread (decision,
mandate, renaming, closing, reopening: the schema CHECK admits nothing else),
and a deposit commits nothing. The system line is the trace of the action:
notification and reading through the existing mechanism, without an additional
object.

The content is capped (`MAX_CONTENT_CHARS`): the guard lives here (a clean
refusal before approaching the database) and in the table CHECK (no client
writes beyond, by any path).
"""

import json
from typing import Optional

from . import messages
from . import decks as ddeck
from .window import window_id

# The content cap, in characters: enough for a long and complex report (about a
# hundred pages of text) without letting a document page become a warehouse.
# The title follows the measure of thread subjects (200).
MAX_CONTENT_CHARS = 100_000
MAX_TITLE_CHARS = 200

# The documents of a thread, in deposit order. One statement per line: the
# migration runs them one by one in ITS transaction, a new database receives
# them in the full script (pattern of `thread_steps`).
DOCUMENTS_SQL = (
    f"""CREATE TABLE IF NOT EXISTS documents (
    id              INTEGER PRIMARY KEY,
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    title           TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND {MAX_TITLE_CHARS}),
    content         TEXT NOT NULL CHECK (length(content) BETWEEN 1 AND {MAX_CONTENT_CHARS}),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    -- Motifs de la garde anti-secrets couverts par l'echappatoire, en JSON —
    -- le patron de `messages.secret_like`.
    secret_like     TEXT,
    created_at      TEXT NOT NULL
) STRICT""",
    "CREATE INDEX IF NOT EXISTS ix_documents_fil ON documents(thread_id, id)",
)

SCHEMA = "".join(stmt + ";\n" for stmt in DOCUMENTS_SQL)

# (v60) The document's archive, additive. NULL: live. `archive_par`: the
# displayed name at the time of the action (not a foreign key).
SQL_V60 = (
    "ALTER TABLE documents ADD COLUMN archive_le TEXT",
    "ALTER TABLE documents ADD COLUMN archive_par TEXT",
)


# The text read is that of the first text block of the linked working document.
# `documents.content` is a vestige written at creation, never re-read: a block
# edited afterwards does not diverge from the reading.
_BLOCK_CONTENT = (
    "(SELECT b.content AS contenu FROM blocks b WHERE b.document_id = d.deck_id "
    "AND b.type = 'texte' ORDER BY b.position, b.id LIMIT 1)")
# The document's version is that of this block (1 at deposit).
_BLOCK_VERSION = (
    "(SELECT b.version FROM blocks b WHERE b.document_id = d.deck_id "
    "AND b.type = 'texte' ORDER BY b.position, b.id LIMIT 1)")
# The archive read is that of the working document (source of the action).
_COLS = ("d.id, d.thread_id, d.title, " + _BLOCK_CONTENT + " AS content, "
         + _BLOCK_VERSION + " AS version, "
         "d.secret_like, d.created_at, d.created_by, d.created_session, d.deck_id AS travail_id, "
         "t.archived_at AS archive_le, t.archived_by AS archive_par, "
         "t.pinned_at AS epingle_le, t.pinned_by AS epingle_par, "
         "t.audience AS destinataire, "
         "a.name AS author_name, a.agent_type AS author_type, "
         "a.repo AS author_repo, mc.name AS author_machine, "
         "sc.code AS author_session_code, sc.role AS author_session_role")
_FROM = ("documents d "
         "JOIN decks t ON t.id = d.deck_id AND t.nature = 'lire' "
         "LEFT JOIN agents a ON a.id = d.created_by "
         "LEFT JOIN machines mc ON mc.id = a.machine_id "
         "LEFT JOIN sessions sc ON sc.id = d.created_session")


async def create(db, thread_id: int, title: str, content: str, agent_id: int,
                 session_id: Optional[int], system_line: str,
                 secret_like: Optional[list[str]], now: str,
                 event_data: Optional[dict] = None,
                 affichage: Optional[str] = None,
                 destinataire: str = "humain",
                 pinned_at: Optional[str] = None,
                 pinned_by: Optional[str] = None) -> tuple[int, int]:
    """Deposits a document and writes its system line in the thread, in the same
    transaction (the thread talks about the document, or nobody does). Returns
    (document id, system message id). The deposit does not advance
    `last_activity_at`: it goes through `messages.insert_system`, which only
    writes `last_message_id`. `affichage`: that of the line. `destinataire`:
    already resolved by `domain/decks.resoudre_destinataire`.
    """
    async with db.transaction() as con:
        # The block is the source of the text. The `content` column keeps the
        # same string, frozen: no read takes it over.
        deck_id = await ddeck.insert_read(
            con, thread_id, title, content, agent_id, session_id, secret_like or [], now,
            destinataire=destinataire, pinned_at=pinned_at, pinned_by=pinned_by)
        cur = await con.execute(
            "INSERT INTO documents (thread_id, title, content, created_by, "
            "created_session, secret_like, created_at, deck_id) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
            (thread_id, title, content, agent_id, session_id,
             json.dumps(secret_like) if secret_like else None, now, deck_id))
        doc_id = cur.lastrowid
        # `event_data`: typed event `document`.
        mid = await messages.insert_system(con, thread_id, system_line, now,
                                           caused_by_agent=agent_id,
                                           caused_by_session=session_id,
                                           event="document",
                                           event_data=event_data, affichage=affichage)
    return doc_id, mid


# The last update line of this author on this document: the only one the new
# version may extend.
_LAST_LINE_VERSION = (
    "SELECT id, caused_by_agent, event, event_data FROM messages "
    "WHERE thread_id = ? AND kind = 'systeme' AND event = 'document' AND deleted_at IS NULL "
    "AND json_extract(event_data, '$.version') IS NOT NULL "
    "AND json_extract(event_data, '$.document') = ? AND caused_by_agent = ? "
    "ORDER BY id DESC LIMIT 1")


async def replace(db, thread_id: int, document_id: int, deck_id: int, bloc_id: int,
                    check, title_text: str, contenu: str, agent_id: int,
                    session_id: Optional[int], now: str, line) -> tuple[int, int, bool]:
    """A new version of the document, in ONE transaction: the text of its block
    (next version, `blocs_versions`), the title (`documents` and the linked
    working document), then the thread line: `ligne(derniere, version)` (the
    service, pure rules) returns `(values, text, group)` from this author's
    last update line (`derniere`, or None); grouped, it is rewritten, otherwise
    a new line is written (event `document`). The document keeps its number.
    Returns (version, line id, grouped).
    """
    done = {}

    async def apres(con, row, version):
        await con.execute("UPDATE documents SET title = ? WHERE id = ? AND thread_id = ?",
                          (title_text, document_id, thread_id))
        await con.execute("UPDATE decks SET title = ? WHERE id = ?",
                          (title_text, deck_id))
        last = await ddeck._one(con, _LAST_LINE_VERSION,
                                      (thread_id, document_id, agent_id))
        value_list, texte, group_up = line(last, version)
        if group_up:
            done["mid"] = last["id"]
            await messages.system_update(con, done["mid"], texte, value_list)
        else:
            done["mid"] = await messages.insert_system(
                con, thread_id, texte, now, caused_by_agent=agent_id,
                caused_by_session=session_id, event="document", event_data=value_list)
        done["regroupee"] = bool(group_up)
    version = await ddeck.replace_body(db, thread_id, bloc_id, check, contenu,
                                             agent_id, session_id, now, apres)
    return version, done["mid"], done["regroupee"]


async def page(db, thread_id: int, after: Optional[int], limit: int,
               recent: bool = False, without_archives: bool = False,
               since: Optional[str] = None) -> tuple[list[dict], int, bool]:
    """The thread's documents by increasing id (deposit order), after the cursor;
    `recent`: by decreasing id, before the cursor. `sans_archives`
    (`?archives=0`): omit the archived ones. `depuis`
    (`domain/participant.lit_depuis`): those deposited from that instant.
    (rows, total, there are more).
    """
    filter_clause = " AND t.archived_at IS NULL" if without_archives else ""
    params: tuple = ()
    if since is not None:
        filter_clause += " AND d.created_at >= ?"
        params = (since,)
    total = (await db.fetchone(
        f"SELECT count(*) AS n FROM documents d "
        f"JOIN decks t ON t.id = d.deck_id AND t.nature = 'lire' "
        f"WHERE d.thread_id = ?{filter_clause}", (thread_id, *params)))["n"]
    op, direction, bound = window_id(after, recent)
    rows = await db.fetchall(
        f"SELECT {_COLS} FROM {_FROM} WHERE d.thread_id = ?{filter_clause} AND d.id {op} ? "
        f"ORDER BY d.id {direction} LIMIT {limit + 1}", (thread_id, *params, bound))
    more = len(rows) > limit
    return rows[:limit], total, more


async def get(db, thread_id: int, document_id: int,
              since: Optional[str] = None) -> Optional[dict]:
    """A document of the thread, with the full identity of its author; None if
    there is none such (another thread's document is not read by mistake as
    this one's), or if it was deposited before `depuis`.
    """
    return await db.fetchone(
        f"SELECT {_COLS} FROM {_FROM} WHERE d.id = ? AND d.thread_id = ? "
        f"AND (? IS NULL OR d.created_at >= ?)",
        (document_id, thread_id, since, since))


async def remove_item(db, thread_id: int, document_id: int, system_line: str, now: str,
                    caused_by_agent: Optional[int], caused_by_session: Optional[int],
                    event_data: dict, archived_by: Optional[str] = None) -> int:
    """Erases the `documents` row (the old number dies) and writes the system line
    saying so, in the same transaction. The messages that looked at it
    (`regard_doc`) stay, without a link. The linked `lire` working document is
    archived if it was not: its blocks stay. Returns the system message id.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT deck_id AS travail_id FROM documents WHERE id = ? AND thread_id = ?",
            (document_id, thread_id))
        row = await cur.fetchone()
        await cur.close()
        deck_id = row[0] if row is not None else None
        await con.execute("UPDATE messages SET viewing_doc = NULL WHERE viewing_doc = ?",
                          (document_id,))
        await con.execute("DELETE FROM documents WHERE id = ? AND thread_id = ?",
                          (document_id, thread_id))
        if deck_id is not None:
            await con.execute(
                "UPDATE decks SET archived_at = ?, archived_by = ?, "
                "pinned_at = NULL, pinned_by = NULL "
                "WHERE id = ? AND nature = 'lire' AND archived_at IS NULL",
                (now, archived_by, deck_id))
        return await messages.insert_system(con, thread_id, system_line, now,
                                            caused_by_agent=caused_by_agent,
                                            caused_by_session=caused_by_session,
                                            event="document", event_data=event_data)


async def set_archive(db, thread_id: int, document_id: int, at: Optional[str],
                        by: Optional[str], system_line: str, now: str,
                        caused_by_agent: Optional[int], caused_by_session: Optional[int],
                        event_data: dict) -> bool:
    """Sets or lifts the archive (`le` None: restore) if the state changes, and
    then writes the system line, in the same transaction. Already in the target
    state: nothing, no line. Returns True if a line was written.
    """
    if at is None:
        sql = ("UPDATE documents SET archived_at = NULL, archived_by = NULL "
               "WHERE id = ? AND thread_id = ? AND archived_at IS NOT NULL")
        params = (document_id, thread_id)
    else:
        sql = ("UPDATE documents SET archived_at = ?, archived_by = ? "
               "WHERE id = ? AND thread_id = ? AND archived_at IS NULL")
        params = (at, by, document_id, thread_id)
    async with db.transaction() as con:
        cur = await con.execute(sql, params)
        if cur.rowcount != 1:
            return False
        # Same archive on the linked working document (the source read by GET);
        # archiving also removes the pin.
        if at is None:
            await con.execute(
                "UPDATE decks SET archived_at = NULL, archived_by = NULL "
                "WHERE id = (SELECT deck_id AS travail_id FROM documents WHERE id = ? AND thread_id = ?)",
                (document_id, thread_id))
        else:
            await con.execute(
                "UPDATE decks SET archived_at = ?, archived_by = ?, "
                "pinned_at = NULL, pinned_by = NULL "
                "WHERE id = (SELECT deck_id AS travail_id FROM documents WHERE id = ? AND thread_id = ?)",
                (at, by, document_id, thread_id))
        await messages.insert_system(con, thread_id, system_line, now,
                                     caused_by_agent=caused_by_agent,
                                     caused_by_session=caused_by_session,
                                     event="document", event_data=event_data)
    return True


async def set_pin(db, thread_id: int, document_id: int, at: Optional[str],
                        by: Optional[str], system_line: Optional[str], now: str,
                        caused_by_agent: Optional[int], caused_by_session: Optional[int],
                        event_data: Optional[dict]) -> bool:
    """Sets or removes the pin of the Markdown document on its linked
    `documents_travail` (`le` None: unpin), and writes the silent system line
    if given (`system_line`). Returns True if the state changed.
    """
    if at is None:
        sql = ("UPDATE decks SET pinned_at = NULL, pinned_by = NULL "
               "WHERE id = (SELECT deck_id AS travail_id FROM documents WHERE id = ? AND thread_id = ?) "
               "AND pinned_at IS NOT NULL")
        params: tuple = (document_id, thread_id)
    else:
        sql = ("UPDATE decks SET pinned_at = ?, pinned_by = ? "
               "WHERE id = (SELECT deck_id AS travail_id FROM documents WHERE id = ? AND thread_id = ?) "
               "AND archived_at IS NULL AND pinned_at IS NULL")
        params = (at, by, document_id, thread_id)
    async with db.transaction() as con:
        cur = await con.execute(sql, params)
        if cur.rowcount != 1:
            return False
        if system_line is not None and event_data is not None:
            await messages.insert_system(con, thread_id, system_line, now,
                                         caused_by_agent=caused_by_agent,
                                         caused_by_session=caused_by_session,
                                         event="document", event_data=event_data)
    return True
