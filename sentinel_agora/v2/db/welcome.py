"""Queries of the welcome sheet (§3.6 of the design).

Read-only, except the "received" of the listed delivery entries, which goes
through `delivery` (same rule as the inbox: the first receipt wins).

- Threads: those the agent participates in, open, from most recent to oldest;
  the route derives from them the orientation view of the sheet (fresh first,
  then the other open ones, compact). The inbox count itself lives in
  `db/delivery.py` (`pending_count`, inbox semantics).
- Not received in a thread. **By session** when the session participates at
  session level: non-deleted agent messages, readable (id >= `reads_from`),
  neither its own nor a sister session's from before its start (the inbox
  rule), beyond ITS `received_upto` in this thread (a relaunch inherits it).
  For a historical **agent-level** participation, the earlier computation [a
  choice]: messages of other authors beyond the largest `received_upto` of all
  the agent's sessions: a new session has received nothing yet, what the agent
  missed is what counts, not the whole thread history.
- Delivery: the identity's entries not yet received (whole agent or this
  session), in order.
"""

from typing import Optional

from ..domain.thread_row import Thread
from .threads import thread_scope as pdb

_MANDATE = ("LEFT JOIN agents ma ON ma.id = t.mandate_holder "
            "LEFT JOIN machines mm ON mm.id = ma.machine_id")
# Columns that are not those of a `Fil`: THIS identity's participation in this
# thread, and the joined mandate holder, returned apart from each `Fil`, not
# mixed into its fields.
_EXTRA = ("reads_from", "my_session", "holder_name", "holder_machine", "holder_owner")


async def open_threads(db, agent_id: int, limit: int,
                       session_id: Optional[int] = None) -> list[tuple[Thread, dict]]:
    """The open threads whose identity (agent, session) is a participant (agent
    level or precise session), most active first, with its `reads_from` and the
    mandate holder.
    """
    rows = await db.fetchall(
        "SELECT t.*, t.access AS acces, p.reads_from, p.session_id AS my_session, "
        "ma.name AS holder_name, mm.name AS holder_machine, mm.owner_user_id AS holder_owner "
        "FROM threads t JOIN thread_participants p ON p.thread_id = t.id AND p.agent_id = ? "
        "AND (p.session_id IS NULL OR p.session_id = ?) "
        f"{_MANDATE} WHERE t.state = 'ouvert' "
        # A single row per thread: the session's if the agent also has an
        # agent-level row.
        "AND NOT (p.session_id IS NULL AND EXISTS (SELECT 1 FROM thread_participants q "
        "WHERE q.thread_id = t.id AND q.agent_id = p.agent_id AND q.session_id = ?)) "
        "ORDER BY t.last_activity_at DESC, t.id DESC LIMIT ?",
        (agent_id, session_id, session_id, limit))
    return [(Thread.depuis_row(r), {k: r[k] for k in _EXTRA}) for r in rows]


async def unreceived_count(db, agent_id: int, thread_id: int, reads_from: int,
                           session_id: Optional[int] = None,
                           excluding: Optional[int] = None) -> int:
    """The messages of a thread not received, for the welcome sheet. `session_id`
    given (session-level participation): those of THIS session; None: the
    historical agent-level participation, counted at agent scale as before.
    `sauf`: a message the session has already received otherwise: the brief of
    its spawn, which it has in its prompt.
    """
    if session_id is not None:
        row = await db.fetchone(
            "SELECT count(*) AS n FROM messages m WHERE m.thread_id = ? AND m.id >= ? "
            "AND m.kind <> 'systeme' AND m.deleted_at IS NULL AND m.archived_at IS NULL "
            "AND (m.author_session IS NULL OR m.author_session <> ?) "
            "AND (m.author_agent <> ? OR m.created_at >= "
            "(SELECT started_at FROM sessions WHERE id = ?)) "
            "AND m.id > coalesce((SELECT r.received_upto FROM thread_receipts r "
            "WHERE r.session_id = ? AND r.thread_id = ?), 0)"
            + (" AND m.id <> ?" if excluding is not None else ""),
            (thread_id, reads_from, session_id, agent_id, session_id, session_id,
             thread_id, *((excluding,) if excluding is not None else ())))
        return row["n"]
    row = await db.fetchone(
        "SELECT count(*) AS n FROM messages m WHERE m.thread_id = ? AND m.id >= ? "
        "AND m.kind <> 'systeme' AND m.deleted_at IS NULL AND m.archived_at IS NULL "
        "AND m.author_agent <> ? "
        "AND m.id > coalesce((SELECT max(r.received_upto) FROM thread_receipts r "
        "JOIN sessions s ON s.id = r.session_id WHERE s.agent_id = ? "
        "AND r.thread_id = ?), 0)",
        (thread_id, reads_from, agent_id, agent_id, thread_id))
    return row["n"]


async def unreceived_breadcrumbs(db, agent_id: int, limit: int,
                            session_id: Optional[int] = None) -> tuple[list[dict], int]:
    """The first `limit` delivery entries not received (emission order), with the
    thread subject, and their total number. Like the inbox, outside the threads
    where the identity is not admitted (an entry without a thread passes). The
    emitter is no longer read: the sheet does not show it.
    """
    refused = await pdb.refused_threads(db, agent_id, [r["thread_id"] for r in await db.fetchall(
        "SELECT DISTINCT thread_id FROM breadcrumbs WHERE to_agent = ? "
        "AND (to_session IS NULL OR to_session = ?) AND received_at IS NULL "
        "AND thread_id IS NOT NULL", (agent_id, session_id))], session_id)
    ids = sorted(refused)
    excluding = (f"AND (b.thread_id IS NULL OR b.thread_id NOT IN ({','.join('?' * len(ids))})) "
            if ids else "")
    mien = ("b.to_agent = ? AND (b.to_session IS NULL OR b.to_session = ?) "
            f"AND b.received_at IS NULL {excluding}")
    total = (await db.fetchone(f"SELECT count(*) AS n FROM breadcrumbs b WHERE {mien}",
                               (agent_id, session_id, *ids)))["n"]
    if not total:
        return [], 0
    rows = await db.fetchall(
        "SELECT b.id, b.thread_id, b.kind, b.line, b.created_at, t.subject AS thread_subject "
        f"FROM breadcrumbs b LEFT JOIN threads t ON t.id = b.thread_id WHERE {mien}"
        "ORDER BY b.id LIMIT ?", (agent_id, session_id, *ids, limit))
    return rows, total
