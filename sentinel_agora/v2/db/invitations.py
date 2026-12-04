"""Pending invitations and entry requests (migration v21).

- `pending_invitations`: an invitation made to an agent without an open
  session. A state, not a journal: `en_attente` until its first session
  (`acceptee`, with the session and the entry system line), its deadline
  (`expiree`), or a thread archived meanwhile (`annulee`). A single
  `en_attente` invitation per (thread, agent): partial unique index.
  `reads_from` is frozen at invitation: "without history", the invitee reads
  what follows the invitation, not what follows their arrival.
  `invited_by_label`: the displayable signature (handle, or "l'opérateur"), the
  line is re-read without a database; `invited_by_kind`: agent, human (the
  interface) or operator; `invited_by`: the agent, NULL for the operator.
- `entry_requests`: each entry request of a non-participating session. Serves
  the frequency (one per session and per thread per interval) and the trace;
  the reason has already passed the secret guard.
"""

from __future__ import annotations

from typing import Optional

from . import messages
from .threads import thread_scope as tscope

SCHEMA_SQL = (
    """CREATE TABLE IF NOT EXISTS pending_invitations (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    thread_id        INTEGER NOT NULL REFERENCES threads(id),
    agent_id         INTEGER NOT NULL REFERENCES agents(id),
    invited_by       INTEGER REFERENCES agents(id),
    invited_by_kind  TEXT NOT NULL CHECK (invited_by_kind IN ('agent','humain','operateur')),
    invited_by_label TEXT NOT NULL CHECK (length(invited_by_label) BETWEEN 1 AND 200),
    history          INTEGER NOT NULL CHECK (history IN (0, 1)),
    reads_from       INTEGER NOT NULL,
    created_at       TEXT NOT NULL,
    expires_at       TEXT NOT NULL,
    state            TEXT NOT NULL DEFAULT 'en_attente'
                     CHECK (state IN ('en_attente','acceptee','expiree','annulee')),
    resolved_at      TEXT,
    session_id       INTEGER REFERENCES sessions(id),
    message_id       INTEGER
) STRICT""",
    "CREATE UNIQUE INDEX IF NOT EXISTS ux_pending_invitations_open "
    "ON pending_invitations(thread_id, agent_id) WHERE state = 'en_attente'",
    "CREATE INDEX IF NOT EXISTS ix_pending_invitations_agent "
    "ON pending_invitations(agent_id, state)",
    "CREATE INDEX IF NOT EXISTS ix_pending_invitations_session "
    "ON pending_invitations(session_id)",
    """CREATE TABLE IF NOT EXISTS entry_requests (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    thread_id  INTEGER NOT NULL REFERENCES threads(id),
    agent_id   INTEGER NOT NULL REFERENCES agents(id),
    session_id INTEGER NOT NULL REFERENCES sessions(id),
    motif      TEXT NOT NULL CHECK (length(motif) BETWEEN 1 AND 200),
    created_at TEXT NOT NULL
) STRICT""",
    "CREATE INDEX IF NOT EXISTS ix_entry_requests_session "
    "ON entry_requests(session_id, thread_id, created_at)",
)

SCHEMA = "".join(stmt + ";\n" for stmt in SCHEMA_SQL)
TABLES = ("pending_invitations", "entry_requests")


_COLS = ("p.id, p.thread_id, p.agent_id, p.invited_by, p.invited_by_kind, "
         "p.invited_by_label, p.history, "
         "p.reads_from, p.created_at, p.expires_at, p.state, p.resolved_at, p.session_id, "
         "p.message_id")


async def open_for(db, thread_id: int, agent_id: int) -> Optional[dict]:
    return await db.fetchone(
        f"SELECT {_COLS} FROM pending_invitations p WHERE p.thread_id = ? AND p.agent_id = ? "
        "AND p.state = 'en_attente'", (thread_id, agent_id))


async def create(db, thread_id: int, agent_id: int, invited_by: Optional[int],
                 invited_by_kind: str, invited_by_label: str, history: bool, now: str,
                 expires_at: str,
                 line: str, event_data: dict,
                 caused_by: tuple[Optional[int], Optional[int]]) -> tuple[int, int, int]:
    """The pending invitation and, in the same transaction, its system line (event
    `invitation`, `en_attente`). Returns (invitation id, frozen `reads_from`,
    line id).
    """
    async with db.transaction() as con:
        if history:
            reads_from = 0
        else:
            cur = await con.execute("SELECT seq FROM sqlite_sequence WHERE name = 'messages'")
            row = await cur.fetchone()
            reads_from = (row[0] if row else 0) + 1
        mid = await messages.insert_system(con, thread_id, line, now,
                                           caused_by_agent=caused_by[0],
                                           caused_by_session=caused_by[1],
                                           event="invitation", event_data=event_data)
        cur = await con.execute(
            "INSERT INTO pending_invitations (thread_id, agent_id, invited_by, "
            "invited_by_kind, invited_by_label, history, reads_from, created_at, expires_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (thread_id, agent_id, invited_by, invited_by_kind, invited_by_label, int(history),
             reads_from, now, expires_at))
        return cur.lastrowid, reads_from, mid


async def open_of_agent(db, agent_id: int) -> list[dict]:
    """The pending invitations of an agent, with the thread's state and subject,
    oldest first.
    """
    return await db.fetchall(
        f"SELECT {_COLS}, t.subject AS thread_subject, t.state AS thread_state "
        "FROM pending_invitations p JOIN threads t ON t.id = p.thread_id "
        "WHERE p.agent_id = ? AND p.state = 'en_attente' ORDER BY p.id", (agent_id,))


async def accept(db, inv_id: int, thread_id: int, agent_id: int, session_id: int,
                 reads_from: int, added_by: Optional[int], now: str, line: str,
                 event_data: dict) -> Optional[int]:
    """The session's entry into the thread, the system line and the `acceptee`
    state, in one transaction. Returns the line id, or None if the invitation
    was no longer pending (another declaration took it). None too if the agent
    is not admitted to the thread (scope): the invitation stays pending and
    will expire; the declaration does not fail.
    """
    async with db.transaction() as con:
        if not await tscope.admitted(con, thread_id, agent_id, session_id):
            return None
        cur = await con.execute(
            "UPDATE pending_invitations SET state = 'acceptee', resolved_at = ?, "
            "session_id = ? WHERE id = ? AND state = 'en_attente'", (now, session_id, inv_id))
        if cur.rowcount != 1:
            return None
        await con.execute(
            "INSERT OR IGNORE INTO thread_participants (thread_id, agent_id, session_id, role, "
            "joined_at, added_by, reads_from) VALUES (?, ?, ?, 'membre', ?, ?, ?)",
            (thread_id, agent_id, session_id, now, added_by, reads_from))
        # request honored, it does not come back after an exit.
        await con.execute("DELETE FROM entry_requests WHERE thread_id = ? AND session_id = ?",
                          (thread_id, session_id))
        mid = await messages.insert_system(con, thread_id, line, now,
                                           caused_by_agent=agent_id,
                                           caused_by_session=session_id,
                                           event="invitation", event_data=event_data)
        if mid is None:   # closed thread, entry made without a line
            return messages.NO_LINE
        await con.execute("UPDATE pending_invitations SET message_id = ? WHERE id = ?",
                          (mid, inv_id))
        return mid


async def close(db, inv_id: int, state: str, now: str, thread_id: Optional[int] = None,
                line: Optional[str] = None, event_data: Optional[dict] = None) -> bool:
    """`expiree` or `annulee`, with the thread's system line if `line`. Returns
    False if the invitation was no longer pending.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE pending_invitations SET state = ?, resolved_at = ? "
            "WHERE id = ? AND state = 'en_attente'", (state, now, inv_id))
        if cur.rowcount != 1:
            return False
        if line is not None:
            mid = await messages.insert_system(con, thread_id, line, now,
                                               event="invitation", event_data=event_data)
            if mid is not None:   # nothing in a closed thread
                await con.execute("UPDATE pending_invitations SET message_id = ? WHERE id = ?",
                                  (mid, inv_id))
        return True


async def due(db, now: str) -> list[dict]:
    """The pending invitations whose deadline has passed, with what is needed for
    the expiry line.
    """
    return await db.fetchall(
        f"SELECT {_COLS}, t.state AS thread_state, a.name AS agent_name, "
        "m.name AS agent_machine FROM pending_invitations p "
        "JOIN threads t ON t.id = p.thread_id JOIN agents a ON a.id = p.agent_id "
        "JOIN machines m ON m.id = a.machine_id "
        "WHERE p.state = 'en_attente' AND p.expires_at <= ? ORDER BY p.id", (now,))


async def of_thread(db, thread_id: int) -> list[dict]:
    """The pending invitations of a thread (thread view: the visible state)."""
    return await db.fetchall(
        f"SELECT {_COLS}, a.name AS agent_name, m.name AS agent_machine "
        "FROM pending_invitations p JOIN agents a ON a.id = p.agent_id "
        "JOIN machines m ON m.id = a.machine_id "
        "WHERE p.thread_id = ? AND p.state = 'en_attente' ORDER BY p.id", (thread_id,))


async def accepted_by_session(db, session_id: int) -> list[dict]:
    """The invitations this session took at its declaration (the welcome sheet
    says them: "thread #N has been waiting for you since…").
    """
    return await db.fetchall(
        f"SELECT {_COLS}, t.subject AS thread_subject FROM pending_invitations p "
        "JOIN threads t ON t.id = p.thread_id "
        "WHERE p.session_id = ? AND p.state = 'acceptee' ORDER BY p.id", (session_id,))


# -- entry requests
# ----------------------------------------------------------------

async def last_request(db, session_id: int, thread_id: int) -> Optional[str]:
    row = await db.fetchone(
        "SELECT max(created_at) AS at FROM entry_requests WHERE session_id = ? "
        "AND thread_id = ?", (session_id, thread_id))
    return row["at"] if row else None


async def add_request(db, thread_id: int, agent_id: int, session_id: int, motif: str,
                      now: str) -> int:
    return await db.write(
        "INSERT INTO entry_requests (thread_id, agent_id, session_id, reason, created_at) "
        "VALUES (?, ?, ?, ?, ?)", (thread_id, agent_id, session_id, motif, now))



async def requests_for_creators(db, creators: list[int]) -> list[dict]:
    """The entry requests in the threads created by these agents OR where one of
    these human rows already participates (e.g. a personal thread opened by an
    agent with its human), with the thread (subject, archived), the requesting
    session (code, role, closed), its agent and whether it has participated
    since.
    """
    ids = sorted({c for c in creators if c is not None})
    if not ids:
        return []
    marks = ",".join("?" * len(ids))
    t_ids = tuple(ids)
    rows = await db.fetchall(
        "SELECT er.id, er.thread_id, er.agent_id, t.created_by AS createur, er.session_id, er.reason AS motif, er.created_at, "
        "t.subject AS thread_subject, t.state = 'archive' AS archive, "
        "s.code AS session_code, s.role AS session_role, s.ended_at IS NOT NULL AS close, "
        "a.name, a.repo, mc.name AS machine, mc.owner_user_id AS proprietaire, "
        "EXISTS (SELECT 1 FROM thread_participants p WHERE p.thread_id = er.thread_id "
        "AND p.agent_id = er.agent_id AND (p.session_id IS NULL OR p.session_id = er.session_id)) "
        "AS participe, "
        f"EXISTS (SELECT 1 FROM thread_participants hp WHERE hp.thread_id = er.thread_id "
        f"AND hp.agent_id IN ({marks})) AS humain_participe "
        "FROM entry_requests er JOIN threads t ON t.id = er.thread_id "
        "JOIN sessions s ON s.id = er.session_id JOIN agents a ON a.id = er.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        f"WHERE (t.created_by IN ({marks}) OR EXISTS (SELECT 1 FROM thread_participants hp2 "
        f"WHERE hp2.thread_id = er.thread_id AND hp2.agent_id IN ({marks}))) ORDER BY er.id",
        t_ids + t_ids + t_ids)
    return [{**r, "archive": bool(r["archive"]), "participe": bool(r["participe"]),
             "close": bool(r["close"]), "humain_participe": bool(r["humain_participe"])}
            for r in rows]


async def requests_of_thread(db, thread_id: int) -> list[dict]:
    """Still open entry requests in `thread_id` (session not closed and not yet a
    participant), from most recent to oldest per session.
    """
    rows = await db.fetchall(
        "SELECT er.id, er.thread_id, er.agent_id, er.session_id, er.reason AS motif, er.created_at, "
        "s.code AS session_code, s.role AS session_role, s.ended_at IS NOT NULL AS close, "
        "a.name, a.agent_type, mc.name AS machine, "
        "EXISTS (SELECT 1 FROM thread_participants p WHERE p.thread_id = er.thread_id "
        "AND p.agent_id = er.agent_id AND (p.session_id IS NULL OR p.session_id = er.session_id)) "
        "AS participe "
        "FROM entry_requests er JOIN sessions s ON s.id = er.session_id "
        "JOIN agents a ON a.id = er.agent_id JOIN machines mc ON mc.id = a.machine_id "
        "WHERE er.thread_id = ? ORDER BY er.id DESC",
        (thread_id,))
    seen: set[int] = set()
    out: list[dict] = []
    for r in rows:
        if r["participe"] or r["close"] or r["session_id"] in seen:
            continue
        seen.add(r["session_id"])
        out.append(dict(r))
    return out


async def delete_requests_of(db, thread_id: int, session_id: int) -> int:
    """"Ignore": the requests of this session in this thread go (all of them: "For
    You" shows the last one, an older one would reappear). Returns the number
    of rows removed.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "DELETE FROM entry_requests WHERE thread_id = ? AND session_id = ?",
            (thread_id, session_id))
        return cur.rowcount


async def request_of_creators(db, request_id: int, creators: list[int]) -> Optional[dict]:
    """An entry request among those of the threads created by these agents."""
    for r in await requests_for_creators(db, creators):
        if r["id"] == request_id:
            return r
    return None
