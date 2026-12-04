"""Journal of refused writes (v20).

Each refusal of an agent write in a thread (`POST /v2/threads/{id}/messages`)
leaves a row: the session (and its agent), the targeted thread, the code and
status of the refusal, the time, and the `User-Agent` header (to know whether
the write comes from a script: `curl/…`, `python-urllib/…`). **Never the
content**: neither the body, an extract, nor the refusal detail (the `missed`
lines of `non_recus` quote others' messages).

A journal, not a state: one row per refusal, unlike `auth_refusals` (aggregated
by reason, subject, IP): the user's question is "who, when, and did they try
again?", every occurrence is needed. The volume is low (a refusal is an
exception); no purge for now (a measurement over a few days).

The read (`lister`) also returns `suivi`: the id of the first message the same
session wrote in the same thread AFTER the refusal: `null` if it has written
nothing since, the lost report being looked for.

Journaling must never change the response: the caller catches any exception
from here (`routes/messages.py`) and returns the original refusal.
"""

from __future__ import annotations

from typing import Optional

USER_AGENT_MAX = 200

SCHEMA_SQL = (
    """CREATE TABLE IF NOT EXISTS write_refusals (
    id         INTEGER PRIMARY KEY,
    at         TEXT NOT NULL,
    session_id INTEGER REFERENCES sessions(id),
    agent_id   INTEGER REFERENCES agents(id),
    -- Pas de REFERENCES : un refus `fil_inconnu` vise un fil qui n'existe pas.
    thread_id  INTEGER,
    geste      TEXT NOT NULL CHECK (geste IN ('message')),
    status     INTEGER NOT NULL CHECK (status BETWEEN 400 AND 599),
    code       TEXT NOT NULL CHECK (length(code) BETWEEN 1 AND 60),
    user_agent TEXT CHECK (user_agent IS NULL OR length(user_agent) <= 200)
) STRICT""",
    "CREATE INDEX IF NOT EXISTS ix_write_refusals_at ON write_refusals(at)",
    "CREATE INDEX IF NOT EXISTS ix_write_refusals_session "
    "ON write_refusals(session_id, thread_id, at)",
)

SCHEMA = "".join(stmt + ";\n" for stmt in SCHEMA_SQL)
TABLES = ("write_refusals",)


def user_agent_court(user_agent: Optional[str]) -> Optional[str]:
    if not user_agent:
        return None
    ua = " ".join(user_agent.split())
    return ua[:USER_AGENT_MAX] or None


async def record(db, *, at: str, session_id: Optional[int], agent_id: Optional[int],
                thread_id: Optional[int], operation: str, status: int, code: str,
                user_agent: Optional[str]) -> int:
    """One row per refusal; returns its id. Without content, by construction: the
    signature receives none.
    """
    return await db.write(
        "INSERT INTO write_refusals (at, session_id, agent_id, thread_id, operation, status, "
        "code, user_agent) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
        (at, session_id, agent_id, thread_id, operation, status, code[:60], user_agent_court(user_agent)))


def _filter(code: Optional[str], since: Optional[str]) -> tuple[str, tuple]:
    where, params = [], []
    if code:
        where.append("w.code = ?")
        params.append(code)
    if since:
        where.append("w.at >= ?")
        params.append(since)
    return ("WHERE " + " AND ".join(where) + " ") if where else "", tuple(params)


async def count(db, code: Optional[str] = None, since: Optional[str] = None) -> int:
    where, params = _filter(code, since)
    row = await db.fetchone(f"SELECT count(*) AS n FROM write_refusals w {where}", params)
    return row["n"]


async def list_all(db, limit: int, offset: int, code: Optional[str] = None,
                 since: Optional[str] = None) -> list[dict]:
    """The refusals, from most recent to oldest, with the author's identity
    (`name@machine`, type, session code), the thread subject and `suivi`.
    """
    where, params = _filter(code, since)
    return await db.fetchall(
        "SELECT w.id, w.at, w.session_id, s.code AS session_code, w.agent_id, "
        # A human is addressed as `name@agora` (domain/identity.adresse).
        "CASE WHEN a.agent_type = 'humain' THEN a.name || '@agora' "
        "ELSE a.name || '@' || mc.name END AS handle, a.agent_type, "
        "w.thread_id, t.subject AS thread_subject, w.operation AS geste, w.status, w.code, w.user_agent, "
        "(SELECT min(m.id) FROM messages m WHERE m.thread_id = w.thread_id "
        " AND m.author_session = w.session_id AND m.created_at > w.at) AS suivi "
        "FROM write_refusals w "
        "LEFT JOIN sessions s ON s.id = w.session_id "
        "LEFT JOIN agents a ON a.id = w.agent_id "
        "LEFT JOIN machines mc ON mc.id = a.machine_id "
        "LEFT JOIN threads t ON t.id = w.thread_id "
        f"{where}ORDER BY w.id DESC LIMIT ? OFFSET ?",
        (*params, limit, offset))
