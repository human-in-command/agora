"""Delivery trail: emission and polling reads (§1.5 and §2.7). See
`db/delivery/__init__.py` for the overview of the package.

A personal, very quiet channel: it is the only thing that wakes a
non-participant. One link, one line; never the content of a discussion: only
the number and subject of the thread, who emits, and the action appear.

Notification rule (who receives an entry, for which event) [a choice]:
- `invitation` (creation of a closed thread, entry of a participant): each
  invitee (the invited session if the invitation targets a session
  (`to_session`), the whole agent otherwise), never the author. No message is
  written at those moments: it is the only thing that wakes them;
- `signal` from Agora (voluntary closing, reopening, mandate transfer): the
  participants without any open session, except the author: at agent level,
  those whose agent has no open session; at session level, those whose session
  is closed: the entry waits for the session that will succeed it by relaunch
  (`_transmettre`). Those that have one already receive the system message in
  their inbox (no double wake-up); a new session starts from the last existing
  message and would not see it, whereas the delivery entry waits for it. Cold
  closing emits none: nobody acted, there is nothing to do;
- `signe` from an agent (`POST /v2/ariane`): the named recipient, who must be
  able to read the thread. It is the deliberate call action: it says "thread N
  is calling you", never the content of messages.
Without a live session, the entry waits: the delivery cursor of a new session
is set just before the first entry not received (§2.4).

`ARIANE_LINE_MAX`, `thread_link`, `ariane_line` live in `presentation.ariane`
(pure rendering): `ARIANE_LINE_MAX` is imported above (used below, to bound the
stored line); callers composing a line or a link go through
`presentation.ariane` directly, not this module.
"""

import json
from typing import Optional

from ...domain.breadcrumbs import ARIANE_LINE_MAX
from .. import identities
from ._common import BREADCRUMBS_MINE
from .views import sender_seen
from .inbox import (BREADCRUMBS_COLUMNS, BREADCRUMBS_JOINS, breadcrumb_view, out_of_scope,
                    owner_of, except_threads)


async def agent_handle(db, agent_id: Optional[int]) -> str:
    """`name@machine`, or "Agora" for an entry emitted by Agora."""
    if agent_id is None:
        return "Agora"
    row = await db.fetchone(
        "SELECT a.name, a.agent_type, mc.name AS machine FROM agents a JOIN machines mc "
        "ON mc.id = a.machine_id WHERE a.id = ?", (agent_id,))
    return identities.handle(row["name"], row["machine"], row.get("agent_type")) if row else "Agora"


async def agent_seen_by(db, agent_id: Optional[int], lecteur: Optional[int]) -> str:
    """Like `agent_handle`, for a line composed for a recipient of owner
    `lecteur`: `name@machine` if theirs, the name alone for someone else's
    (`vues.emetteur_vu`). "Agora" for an entry emitted by Agora.
    """
    if agent_id is None:
        return "Agora"
    # A human row belongs to its user (`a.user_id`), not to the owner of the
    # machine where it is declared.
    row = await db.fetchone(
        f"SELECT a.name, a.agent_type, mc.name AS machine, {_owner('a', 'mc')} AS owner "
        "FROM agents a JOIN machines mc ON mc.id = a.machine_id WHERE a.id = ?", (agent_id,))
    return (sender_seen(row["name"], row["machine"], row["owner"], lecteur, row.get("agent_type"))
            if row else "Agora")


async def emit(db, to_agents: list, thread_id: Optional[int], kind: str, line: str,
               from_agent: Optional[int], now: str) -> list[int]:
    """One delivery entry per recipient (duplicates removed, order kept), in a
    transaction. Returns the created ids. A recipient is an agent id (the whole
    agent) or a pair `(agent_id, session_id)`: `session_id` None: the whole
    agent; a value: that session only.
    """
    seen: list[tuple[int, Optional[int]]] = []
    for dest in to_agents:
        key = tuple(dest) if isinstance(dest, (tuple, list)) else (dest, None)
        if key[0] is not None and key not in seen:
            seen.append(key)
    if not seen:
        return []
    # A human has no session: their entries would never be received or
    # acknowledged. They read through the web interface, which reads the
    # threads.
    ids_ = list(dict.fromkeys(a for a, _ in seen))
    marks = ",".join("?" * len(ids_))
    rows = await db.fetchall(
        f"SELECT id FROM agents WHERE id IN ({marks}) AND agent_type <> ?",
        (*ids_, identities.HUMAN_TYPE))
    keep = {r["id"] for r in rows}
    seen = [k for k in seen if k[0] in keep]
    if not seen:
        return []
    ids = []
    async with db.transaction() as con:
        for aid, sid in seen:
            cur = await con.execute(
                "INSERT INTO breadcrumbs (to_agent, to_session, thread_id, kind, line, "
                "from_agent, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
                (aid, sid, thread_id, kind, line[:ARIANE_LINE_MAX], from_agent, now))
            ids.append(cur.lastrowid)
    return ids


async def participants_without_session(
        db, thread_id: int, exclude: Optional[int],
        exclude_session: Optional[int] = None) -> list[tuple[int, Optional[int]]]:
    """The thread participants that no open session serves (by identity): an
    agent-level row whose agent has no open session, a session row whose
    session is closed. Those served by an open session already receive the
    system message in its inbox; a new session starts from the last existing
    message and would not see it. The author of the action is excluded: its
    whole agent (`exclude`) if `exclude_session` is None, its session row and
    the whole-agent row otherwise. Returns pairs (agent_id, session_id).
    """
    rows = await db.fetchall(
        "SELECT p.agent_id, p.session_id FROM thread_participants p WHERE p.thread_id = ? "
        "AND NOT (p.agent_id IS ? AND (? IS NULL OR p.session_id IS NULL "
        "OR p.session_id = ?)) "
        "AND ((p.session_id IS NULL AND NOT EXISTS (SELECT 1 FROM sessions s "
        "WHERE s.agent_id = p.agent_id AND s.ended_at IS NULL)) "
        "OR (p.session_id IS NOT NULL AND EXISTS (SELECT 1 FROM sessions s "
        "WHERE s.id = p.session_id AND s.ended_at IS NOT NULL))) "
        "ORDER BY p.agent_id, p.session_id",
        (thread_id, exclude, exclude_session, exclude_session))
    return [(r["agent_id"], r["session_id"]) for r in rows]


async def breadcrumbs_get(db, breadcrumb_id: int) -> Optional[dict]:
    rows = await breadcrumbs_rows(db, "b.id = ?", (breadcrumb_id,), 1)
    return rows[0] if rows else None


async def breadcrumbs_rows(db, where: str, params: tuple, limit: int) -> list[dict]:
    return await db.fetchall(
        f"{BREADCRUMBS_COLUMNS}, b.received_at, b.received_mode {BREADCRUMBS_JOINS}"
        f"WHERE {where} ORDER BY b.id LIMIT ?", (*params, limit))


async def breadcrumbs_page(db, agent_id: int, after: int, limit: int,
                      session_id: Optional[int] = None) -> tuple[list[dict], bool, int]:
    """The delivery entries of the identity (those of the whole agent and of this
    session) with an id greater than `after`, in order. Returns (rows, there
    are more, total beyond `after`). Like the inbox, outside the threads where
    the identity is not admitted (an entry without a thread passes); someone
    else's emitter without their machine, with the "external" mention.
    """
    except_value, ids = except_threads("b.thread_id", await out_of_scope(db, agent_id, after, session_id),
                      without_thread=True)
    rows = await breadcrumbs_rows(db, f"{BREADCRUMBS_MINE} AND b.id > ? {except_value}",
                              (agent_id, session_id, after, *ids), limit + 1)
    row = await db.fetchone(
        f"SELECT count(*) AS n FROM breadcrumbs b WHERE {BREADCRUMBS_MINE} AND b.id > ? {except_value}",
        (agent_id, session_id, after, *ids))
    lecteur = await owner_of(db, agent_id) if rows else None
    return [breadcrumb_view(r, lecteur) for r in rows[:limit]], len(rows) > limit, row["n"]


def _owner(agent: str, machine: str) -> str:
    """The expression of `boite._PROPRIETAIRE` (the same as `db/threads/thread_scope`),
    for given aliases: the user of a human row, otherwise the owner of its
    machine.
    """
    return (f"CASE WHEN {agent}.user_id IS NOT NULL THEN {agent}.user_id "
            f"ELSE {machine}.owner_user_id END")


async def signals_since(db, since: str, threads, lecteur: Optional[int],
                        limit: int = 50) -> list[dict]:
    """The `signal` and `signe` entries set since `since` (ISO), most recent
    first, for the interface: read-only, no acknowledgement is set (the receipt
    stays with the agent: inbox and `GET /v2/ariane`). The kinds `signal` and
    `signe`: invitations are thread life events, carried by the thread nodes of
    the Network view. The emitter may be Agora (`from_agent` NULL): its columns
    then come out NULL, while `to` is always there (`to_agent` NOT NULL).
    `from_owner`, `to_owner`, their owners (that of a human row is its user),
    to decide "one's own" by owner, never by handle (`services/vue_reseau`).
    Filtered BEFORE the cut at `limit`: those of `fils` (the reader's Network
    threads) and, without a thread, those addressed to an agent of `lecteur`
    (the rule of `vue_reseau.ariane_visible`, which stays the guard).
    """
    return await db.fetchall(
        "SELECT b.id, b.thread_id, b.kind, b.line, b.created_at, b.received_at, "
        "t.subject AS thread_subject, "
        "fa.name AS from_name, fam.name AS from_machine, "
        f"{_owner('fa', 'fam')} AS from_owner, "
        "ta.name AS to_name, tam.name AS to_machine, ts.code AS to_session_code, "
        f"{_owner('ta', 'tam')} AS to_owner "
        "FROM breadcrumbs b LEFT JOIN threads t ON t.id = b.thread_id "
        "LEFT JOIN agents fa ON fa.id = b.from_agent "
        "LEFT JOIN machines fam ON fam.id = fa.machine_id "
        "JOIN agents ta ON ta.id = b.to_agent "
        "LEFT JOIN machines tam ON tam.id = ta.machine_id "
        "LEFT JOIN sessions ts ON ts.id = b.to_session "
        "WHERE b.kind IN ('signal', 'signe') AND b.created_at >= ? "
        "AND (b.thread_id IN (SELECT value FROM json_each(?)) "
        f"     OR (b.thread_id IS NULL AND {_owner('ta', 'tam')} = ?)) "
        "ORDER BY b.id DESC LIMIT ?", (since, json.dumps(sorted(threads)), lecteur, limit))


async def mark_ariane_received(db, agent_id: int, ids: list[int], mode: str, now: str,
                               session_id: Optional[int] = None) -> None:
    """The "received" of entries served outside the inbox (polling read): the
    first receipt wins, as for the inbox acknowledgement. Only those of the
    identity (whole agent or this session).
    """
    if not ids:
        return
    marks = ",".join("?" * len(ids))
    await db.write(
        f"UPDATE breadcrumbs SET received_at = ?, received_mode = ? WHERE to_agent = ? "
        "AND (to_session IS NULL OR to_session = ?) "
        f"AND received_at IS NULL AND id IN ({marks})", (now, mode, agent_id, session_id, *ids))
