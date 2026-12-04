"""The pulse: who am I, Pulse view, overview: aggregated reads, without a decision
to extract (states are derived at the caller, `domain/pulse.py`).

Split out of `db/identities.py`.
"""

import asyncio
import dataclasses
from typing import Optional

from ...domain.declaration import HUMAN_TYPE
from ...domain.identity import read_address
from ...domain.session import Session
from .. import communs
from .sessions import wakeup_cols

# What the pulse shows of an open session (§1.5). The code of the original
# session of a relaunch comes from an additional join.
_PULSE_SESSION_COLS = (
    "s.id, s.agent_id, s.code, s.role, s.session_key, s.adapter, s.wake_mode, "
    "s.started_at, s.last_seen_at, "
    "s.relaunch_of, ro.code AS relaunch_of_code, s.relaunch_state, "
    "s.last_pulse_at, s.pulse_state, s.waiting_until, s.push_paused_at, "
    "s.last_read_at, s.pid, s.cwd, s.presence, s.presence_note, s.presence_at, "
    # The session measurements ("busy" state, gauge); `mesure_du`, the age of
    # the value; the measurement contract (nature of the value, stated
    # failure).
    "s.model AS modele, s.context_used AS contexte_utilise, s.context_max AS contexte_max, s.in_turn AS en_tour, s.measured_at AS mesure_le, s.measured_for AS mesure_du, "
    "s.nature, s.metric_state AS mesure_etat, s.metric_reason AS mesure_raison, "
    # The DEFAULT nature of the value is deduced from the tool (an old
    # connector does not say "cumulative" for cursor).
    "a2.agent_type, "
    # Who delivers it (the connector, if it claimed it); what the connector
    # declares about its wake-up (the deduced mode).
    "s.deliverer AS livreur, s.delivery_blocked AS livraison_bloquee, s.delivery_blocked_at AS livraison_bloquee_a, " + wakeup_cols())
_PULSE_SESSION_FROM = ("FROM sessions s LEFT JOIN sessions ro ON ro.id = s.relaunch_of "
                       "LEFT JOIN agents a2 ON a2.id = s.agent_id")


# -- "who am I" -------------------------------------------------------
#
# A session that no longer knows which one it is finds its sisters: the live
# sessions (not closed; expiry closes them) of its agent on its machine, most
# recent first, with their latest messages.

_WHO_COLS = ("s.id, s.code, s.role, s.started_at, s.last_seen_at, s.last_pulse_at, "
             "s.waiting_until, s.in_turn AS en_tour, s.measured_at AS mesure_le, "
             "s.adapter, s.wake_mode, a.agent_type, a.repo, a.name, m.name AS machine, "
             "s.deliverer AS livreur, s.delivery_blocked AS livraison_bloquee, " + wakeup_cols())


# (Decision D3) A liaison (the session holding a non-withdrawn availability) is
# not a candidate: `candidates` would give it, with its code, to any session of
# the machine. A withdrawn liaison becomes an ordinary session again.
_OUTSIDE_LIAISON = ("NOT EXISTS (SELECT 1 FROM availabilities av "
                 "WHERE av.liaison_session_id = {s} AND av.revoked_at IS NULL)")


def _who_filter(agent_type: Optional[str], repo: Optional[str]) -> tuple[str, list]:
    where, params = [_OUTSIDE_LIAISON.format(s="s.id")], []
    if agent_type:
        where.append("a.agent_type = ?")
        params.append(agent_type)
    if repo:
        where.append("a.repo = ?")
        params.append(repo)
    return ((" AND " + " AND ".join(where)) if where else ""), params


async def who_count(db, machine_id: int, agent_type: Optional[str],
                    repo: Optional[str]) -> int:
    w, params = _who_filter(agent_type, repo)
    row = await db.fetchone(
        "SELECT count(*) AS n FROM sessions s JOIN agents a ON a.id = s.agent_id "
        f"WHERE s.ended_at IS NULL AND a.machine_id = ?{w}", [machine_id, *params])
    return row["n"]


async def who_page(db, machine_id: int, agent_type: Optional[str], repo: Optional[str],
                   limit: int, offset: int) -> list[Session]:
    """The live sessions of this machine (filters `agent_type`, `repo`), most
    recent first.
    """
    w, params = _who_filter(agent_type, repo)
    rows = await db.fetchall(
        f"SELECT {_WHO_COLS} {communs.SESSIONS_AGENTS_MACHINES} "
        f"WHERE s.ended_at IS NULL AND a.machine_id = ?{w} "
        "ORDER BY s.id DESC LIMIT ? OFFSET ?", [machine_id, *params, limit, offset])
    return [Session.depuis_row(r) for r in rows]


async def last_messages(db, session_id: int, limit: int = 3) -> list[dict]:
    """The last `limit` messages written by a session (thread: id and subject;
    first line of the content, which the route truncates), chronological.
    Nothing for a liaison.
    """
    rows = await db.fetchall(
        "SELECT m.id, m.thread_id, t.subject AS thread_subject, m.content, m.created_at "
        "FROM messages m JOIN threads t ON t.id = m.thread_id "
        "WHERE m.author_session = ? AND m.deleted_at IS NULL "
        f"AND {_OUTSIDE_LIAISON.format(s='m.author_session')} "
        "ORDER BY m.id DESC LIMIT ?", (session_id, limit))
    return list(reversed(rows))


# Threads an agent listens to: non-archived, where it is a participant (§1.5).
# DISTINCT threads: an agent with an agent-level row and a session row in the
# same thread (or two sessions) counts only once.
_LISTENED = ("SELECT count(DISTINCT tp.thread_id) FROM thread_participants tp "
             "JOIN threads t ON t.id = tp.thread_id "
             "WHERE tp.agent_id = a.id AND t.state <> 'archive'")


def _pulse_filter(machine: Optional[str], agent: Optional[str],
                  among: Optional[list[int]] = None) -> tuple[str, list]:
    where, params = [], []
    # `parmi`, the caller's agents (`domain/propriete`); None, no bound.
    if among is not None:
        where.append(f"a.id IN ({','.join('?' * len(among))})" if among else "0")
        params += among
    if machine:
        where.append("m.name = ?")
        params.append(machine)
    if agent:
        # `name@agora` designates the human of that name; `name@machine`
        # (agent, or old shape of a human) and `name` as before.
        n, mach, human = read_address(agent)
        if human:
            where.append("a.name = ? AND a.agent_type = ?")
            params += [n, HUMAN_TYPE]
        elif mach is not None:
            where.append("a.name = ? AND m.name = ?")
            params += [n, mach]
        else:
            where.append("a.name = ?")
            params.append(n)
    return (" WHERE " + " AND ".join(where)) if where else "", params


async def owner_agents(db) -> list[dict]:
    """Each agent and its owner (`communs.PROPRIETAIRE_AGENT`), to bound the pulse
    to the caller's agents.
    """
    return await db.fetchall(
        f"SELECT a.id, {communs.PROPRIETAIRE_AGENT} AS proprietaire "
        f"FROM {communs.AGENTS_MACHINES} ORDER BY a.id")


async def count_agents(db, machine: Optional[str], agent: Optional[str],
                       among: Optional[list[int]] = None) -> int:
    w, params = _pulse_filter(machine, agent, among)
    row = await db.fetchone(
        f"SELECT count(*) AS n FROM {communs.AGENTS_MACHINES}{w}", params)
    return row["n"]


async def pulse_page(db, machine: Optional[str], agent: Optional[str],
                     limit: int, offset: int, among: Optional[list[int]] = None) -> list[dict]:
    """A page of agents (sorted by machine then name), each with its open
    sessions, the number of its closed sessions and that of the threads it
    listens to (non-archived, where it participates: §1.5, nothing is stored).
    The raw pulse columns: the state is derived in the route
    (`domain/pulse.py`). `parmi`: only those agents.
    """
    w, params = _pulse_filter(machine, agent, among)
    agents = await db.fetchall(
        "SELECT a.id, a.name, a.agent_type, a.repo, a.created_at, a.last_seen_at, "
        "       m.name AS machine, m.id AS machine_id, m.kind AS machine_kind, "
        "       (SELECT count(*) FROM sessions s WHERE s.agent_id = a.id "
        "        AND s.ended_at IS NOT NULL) AS sessions_ended, "
        f"      ({_LISTENED}) AS threads_listened "
        f"FROM {communs.AGENTS_MACHINES}{w} "
        "ORDER BY m.name, a.name LIMIT ? OFFSET ?", (*params, limit, offset))
    if not agents:
        return []
    ids = [a["id"] for a in agents]
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        f"SELECT {_PULSE_SESSION_COLS} {_PULSE_SESSION_FROM} "
        f"WHERE s.agent_id IN ({marks}) AND s.ended_at IS NULL ORDER BY s.id", ids)
    sessions = [Session.depuis_row(r) for r in rows]
    listened = await session_listened(db, [s.id for s in sessions])
    by_agent: dict[int, list[Session]] = {}
    for s in sessions:
        by_agent.setdefault(s.agent_id, []).append(
            dataclasses.replace(s, threads_listened=listened.get(s.id, 0)))
    for a in agents:
        a["sessions"] = by_agent.get(a["id"], [])
    return agents


async def session_listened(db, session_ids: list[int]) -> dict[int, int]:
    """The non-archived threads each session listens to (by participating
    session): those where its agent participates at agent level, plus those
    where it participates itself. One query for the pulse page.
    """
    if not session_ids:
        return {}
    marks = ",".join("?" * len(session_ids))
    rows = await db.fetchall(
        "SELECT s.id AS session_id, count(DISTINCT tp.thread_id) AS n FROM sessions s "
        "JOIN thread_participants tp ON tp.agent_id = s.agent_id "
        "AND (tp.session_id IS NULL OR tp.session_id = s.id) "
        "JOIN threads t ON t.id = tp.thread_id AND t.state <> 'archive' "
        f"WHERE s.id IN ({marks}) GROUP BY s.id", session_ids)
    return {r["session_id"]: r["n"] for r in rows}


async def liveness_of(db, agent_ids: list[int]) -> list[dict]:
    """The given agents (identity), each with its open sessions (pulse columns),
    in the order of the given ids: the state of each recipient of a message
    (`recipients_status`).
    """
    ids = list(dict.fromkeys(agent_ids))
    if not ids:
        return []
    marks = ",".join("?" * len(ids))
    agents = await db.fetchall(
        "SELECT a.id, a.name, a.agent_type, a.repo, m.name AS machine, m.id AS machine_id "
        f"FROM {communs.AGENTS_MACHINES} WHERE a.id IN ({marks})", ids)
    rows = await db.fetchall(
        f"SELECT {_PULSE_SESSION_COLS} {_PULSE_SESSION_FROM} "
        f"WHERE s.agent_id IN ({marks}) AND s.ended_at IS NULL ORDER BY s.id", ids)
    sessions = [Session.depuis_row(r) for r in rows]
    by_agent: dict[int, list[Session]] = {}
    for s in sessions:
        by_agent.setdefault(s.agent_id, []).append(s)
    order = {aid: i for i, aid in enumerate(ids)}
    agents.sort(key=lambda a: order[a["id"]])
    for a in agents:
        a["sessions"] = by_agent.get(a["id"], [])
    return agents


# -- overview ------------------------------------------------

# The columns of a session of the overview: the pulse (state derived at the
# caller) plus the end of life (ended sessions stay visible there when they
# talked during the period) and the identity of its agent. `adapter`, `livreur`
# and the wake-up declaration (columns extracted in SQL), for the sentence
# "what can be expected" (`domain/pulse.attente`).
_WINDOW_SESSION_COLS = (
    "s.id, s.agent_id, s.code, s.role, s.wake_mode, s.started_at, s.last_seen_at, "
    "s.ended_at, s.end_reason, s.last_pulse_at, s.waiting_until, s.push_paused_at, "
    "s.in_turn AS en_tour, s.measured_at AS mesure_le, s.adapter, s.deliverer AS livreur, "
    "s.delivery_blocked AS livraison_bloquee, s.delivery_blocked_at AS livraison_bloquee_a, " + wakeup_cols() + ", "
    "a.name, a.agent_type, a.repo, m.name AS machine, m.owner_user_id AS proprietaire")


async def sessions_window(db, author_ids: list[int], present_since: str) -> list[Session]:
    """The sessions of an overview period, one query: those that wrote
    (`author_ids`: the period keeps them, ended ones included: they talked),
    and the open sessions whose last sign of life (pulse, call or declaration:
    SQLite's scalar `max` ignores NULLs) dates from `present_since`. The raw
    pulse columns: the state is derived at the caller, as everywhere.
    """
    ids = list(dict.fromkeys(author_ids))
    amarks = ",".join("?" * len(ids)) if ids else ""
    where = (f"s.id IN ({amarks}) OR " if ids else "") + \
            "(s.ended_at IS NULL AND max(coalesce(s.last_pulse_at, s.started_at), coalesce(s.last_seen_at, s.started_at), s.started_at) >= ?)"
    params = [*ids, present_since]
    rows = await db.fetchall(
        f"SELECT {_WINDOW_SESSION_COLS} "
        f"{communs.SESSIONS_AGENTS_MACHINES} "
        f"WHERE {where} ORDER BY s.id", params)
    if len(rows) > 500:     # off the event loop, like `db/capabilities/sessions.py`
        return await asyncio.to_thread(lambda: [Session.depuis_row(r) for r in rows])
    return [Session.depuis_row(r) for r in rows]


# -- Network view of the interface --------------------------------------------


async def all_agents(db) -> list[dict]:
    """All the agents with their machine, by machine then name: the nodes of the
    Network view (an agent without an open session stays visible there,
    absent). With their `proprietaire` (owner; the caller only keeps theirs).
    """
    return await db.fetchall(
        "SELECT a.id, a.name, a.agent_type, a.repo, a.last_seen_at, "
        f"{communs.PROPRIETAIRE_AGENT} AS proprietaire, "
        f"m.name AS machine FROM {communs.AGENTS_MACHINES} "
        "ORDER BY m.name, a.name")


async def human_agents(db, user_id: Optional[int] = None) -> list[dict]:
    """The human agents with their machine, by machine then name: identities
    without sessions, forever: the overview shows them as full-fledged nodes,
    even silent (a human does not "leave": neither pulse nor expiry). With the
    displayed name of their user; `user_id`: only theirs.
    """
    filtered, params = ("AND a.user_id = ? ", (HUMAN_TYPE, user_id)) if user_id is not None \
        else ("", (HUMAN_TYPE,))
    return await db.fetchall(
        "SELECT a.id, a.name, a.agent_type, a.repo, a.last_seen_at, a.user_id, "
        "(SELECT u.display_name FROM users u WHERE u.id = a.user_id) AS display_name, "
        f"m.name AS machine FROM {communs.AGENTS_MACHINES} "
        f"WHERE a.agent_type = ? {filtered}ORDER BY m.name, a.name", params)


async def owner_humans(db, agent_id: int) -> list[dict]:
    """The human rows of the owner of an agent's machine (`human_agents` of their
    user); none if the machine has no owner.
    """
    row = await db.fetchone(
        "SELECT mc.owner_user_id AS uid FROM agents a JOIN machines mc "
        "ON mc.id = a.machine_id WHERE a.id = ?", (agent_id,))
    if row is None or row["uid"] is None:
        return []
    return await human_agents(db, user_id=row["uid"])


async def previous_relaunches(db, session_ids: list[int]) -> list[dict]:
    """The relaunch lineage of the given sessions, one query (Network view): each
    session of the lineage, going up `relaunch_of` (`relaunch_state =
    'relance'`: relaunch, resume, handoff successor, like `sessions.lineage`),
    with `id`, `code` and `precedent` (NULL: the first). Sessions without a
    predecessor return their row too; an empty list reads nothing.
    """
    ids = sorted({i for i in session_ids if i is not None})
    if not ids:
        return []
    marks = ",".join("?" * len(ids))
    return await db.fetchall(
        "WITH RECURSIVE l(id) AS ("
        f"SELECT id FROM sessions WHERE id IN ({marks}) UNION "
        "SELECT s.relaunch_of FROM sessions s JOIN l ON s.id = l.id "
        "WHERE s.relaunch_state = 'relance' AND s.relaunch_of IS NOT NULL) "
        "SELECT s.id, s.code, CASE WHEN s.relaunch_state = 'relance' "
        "THEN s.relaunch_of END AS precedent FROM sessions s JOIN l ON l.id = s.id "
        "ORDER BY s.id", tuple(ids))
